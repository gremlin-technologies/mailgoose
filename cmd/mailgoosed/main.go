// Command mailgoosed is the mailgoose server: the HTTP API, the queue
// worker and database migrations, in one binary and one container image.
//
// ECS starts the image with ["serve"] for the API service and ["worker"] for
// the worker service (see infra/modules/stack).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/gremlin-technologies/mailgoose/internal/admin"
	"github.com/gremlin-technologies/mailgoose/internal/api"
	"github.com/gremlin-technologies/mailgoose/internal/auth"
	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/billing"
	"github.com/gremlin-technologies/mailgoose/internal/campaigns"
	"github.com/gremlin-technologies/mailgoose/internal/config"
	"github.com/gremlin-technologies/mailgoose/internal/contacts"
	"github.com/gremlin-technologies/mailgoose/internal/credits"
	"github.com/gremlin-technologies/mailgoose/internal/db"
	"github.com/gremlin-technologies/mailgoose/internal/domains"
	"github.com/gremlin-technologies/mailgoose/internal/emailcheck"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/forms"
	"github.com/gremlin-technologies/mailgoose/internal/images"
	"github.com/gremlin-technologies/mailgoose/internal/linkrisk"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/mailchimp"
	"github.com/gremlin-technologies/mailgoose/internal/reports"
	"github.com/gremlin-technologies/mailgoose/internal/segments"
	"github.com/gremlin-technologies/mailgoose/internal/senders"
	"github.com/gremlin-technologies/mailgoose/internal/sending"
	"github.com/gremlin-technologies/mailgoose/internal/sesevents"
	"github.com/gremlin-technologies/mailgoose/internal/signups"
	"github.com/gremlin-technologies/mailgoose/internal/testmode"
	"github.com/gremlin-technologies/mailgoose/internal/tracking"
	"github.com/gremlin-technologies/mailgoose/internal/unsubscribe"
	"github.com/gremlin-technologies/mailgoose/internal/version"
	"github.com/gremlin-technologies/mailgoose/internal/web"
	"github.com/gremlin-technologies/mailgoose/internal/worker"
)

func main() {
	// JSON lines on stdout, which ECS ships to CloudWatch Logs. A line logged
	// with a request's or a queue message's context carries its request_id,
	// or its queue and message_id, so one request or job can be followed
	// across components (OPS-4). Lines at level ERROR feed the error alarm
	// (infra/modules/monitoring).
	log := slog.New(worker.LogWithJobs(api.LogWithRequestIDs(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))))
	slog.SetDefault(log)
	setMemoryLimit(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := newRoot(log).ExecuteContext(ctx); err != nil {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func newRoot(log *slog.Logger) *cobra.Command {
	root := &cobra.Command{
		Use:           "mailgoosed",
		Short:         "The mailgoose server: API, worker and migrations",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		&cobra.Command{
			Use:   "serve",
			Short: "Run the HTTP API",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), log) },
		},
		&cobra.Command{
			Use:   "worker",
			Short: "Drain the send and SES events queues, and run CSV imports",
			Args:  cobra.NoArgs,
			RunE:  func(cmd *cobra.Command, _ []string) error { return runWorker(cmd.Context(), log) },
		},
		newMigrateCmd(log),
		newAdminCmd(log),
		&cobra.Command{
			Use:   "version",
			Short: "Print the version",
			Args:  cobra.NoArgs,
			Run: func(cmd *cobra.Command, _ []string) {
				v := version.Get()
				fmt.Fprintln(cmd.OutOrStdout(), v.Version, v.Commit)
			},
		},
	)
	return root
}

func serve(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log = log.With("env", cfg.AppEnv)
	log.Info("starting api", "version", version.Get().Version)

	srv := &api.Server{Log: log, RateLimitPerMinute: cfg.RateLimitPerMinute, TrustedOrigins: cfg.WebOrigins,
		// The API serves the web app (MG-41), so its public URL is the web app's.
		WebURL: cfg.PublicBaseURL, AbuseEmail: cfg.AbuseEmail,
		// The email check fetches links, never private addresses.
		Links: &emailcheck.HTTPLinks{}}
	if cfg.WebDir != "" {
		app, err := web.New(os.DirFS(cfg.WebDir))
		if err != nil {
			return err
		}
		srv.Web = app
		log.Info("serving the web app", "dir", cfg.WebDir)
	}
	if cfg.Database.Configured() {
		pool, err := openDB(ctx, cfg)
		if err != nil {
			return err
		}
		defer pool.Close()
		srv.DB = pool
		srv.Idempotency = api.PGIdempotencyStore{DB: pool}
		srv.Credits = &credits.Ledger{DB: pool}
		srv.Contacts = &contacts.Service{DB: pool, Checks: contacts.ImportChecks(cfg.ImportHold)}
		srv.Emails = &emails.Service{DB: pool}
		srv.Forms = &forms.Service{DB: pool}
		srv.Campaigns = &campaigns.Service{DB: pool}
		srv.Unsubscribe = &unsubscribe.Service{DB: pool}
		srv.Tracking = &tracking.Service{DB: pool, Unsubscribe: srv.Unsubscribe}
		srv.Reports = &reports.Service{DB: pool}
		srv.Segments = &segments.Service{DB: pool, Contacts: srv.Contacts}
		srv.Automations = &automations.Service{DB: pool}
		if srv.Billing, err = newBilling(cfg, pool, log); err != nil {
			return err
		}
		if srv.Domains, err = newDomains(ctx, cfg, pool, log); err != nil {
			return err
		}
		if srv.Images, srv.ImageFiles, err = newImages(ctx, cfg, pool, log); err != nil {
			return err
		}
		// Mailchimp exports (MG-72) are uploaded to the API, which also makes
		// their emails, since only the API may store images.
		srv.Contacts.Prices = srv.Billing.Prices
		srv.Mailchimp = &mailchimp.Store{DB: pool}
		srv.MailchimpMaxMembers = cfg.MailchimpImportMaxContacts
		// Connecting a Mailchimp account (MG-73) needs the registered
		// Mailchimp app's id and secret; without them it answers 503.
		srv.MailchimpConnections = &mailchimp.Connections{DB: pool, OAuth: &mailchimp.OAuth{
			ClientID: cfg.MailchimpClientID, ClientSecret: cfg.MailchimpClientSecret,
			RedirectURL: strings.TrimRight(cfg.PublicBaseURL, "/") + api.MailchimpCallbackPath}}
		if !srv.MailchimpConnections.Configured() {
			log.Info("connecting Mailchimp accounts is off: MAILCHIMP_CLIENT_ID and MAILCHIMP_CLIENT_SECRET aren't both set")
		}
		mailchimpEmails := &mailchimp.EmailJob{Store: srv.Mailchimp, MaxMembers: cfg.MailchimpImportMaxContacts,
			Importer:  &mailchimp.EmailImporter{Emails: srv.Emails, Images: srv.Images},
			FieldTags: srv.Contacts.MailchimpImportFieldTags}
		// Fetches from a connected Mailchimp account (MG-74) run here too:
		// only the API has the Mailchimp app's secret that opens the token.
		mailchimpFetches := &mailchimp.FetchJob{Store: srv.Mailchimp, Connections: srv.MailchimpConnections,
			Save: srv.SaveFetched, MaxMembers: cfg.MailchimpImportMaxContacts}

		sender, err := mail.New(ctx, cfg)
		if err != nil {
			return err
		}
		sender = guardSender(cfg, pool, sender)
		alerts := &sending.OpsAlert{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "alerts@" + cfg.SystemSendingDomain},
			To: cfg.OpsAlertEmail, Log: log.With("component", "alerts")}
		srv.LinkSafety = newLinkSafety(cfg, log)
		// A form's text and consent links are looked up when it's saved
		// (MG-155), with the same cache.
		srv.Forms.Safety = srv.LinkSafety
		// Who customers' email goes from (MG-85): their verified domain, or
		// the shared sending domain for a verified sender.
		srv.Senders = &senders.Resolver{DB: pool, Domains: srv.Domains, Shared: cfg.SharedSendingDomain}
		if cfg.SharedSendingDomain != "" {
			log.Info("shared sending is on", "domain", cfg.SharedSendingDomain)
		}
		srv.Sending = &sending.Service{DB: pool, Campaigns: srv.Campaigns, Emails: srv.Emails,
			Settings: &auth.Service{DB: pool}, Domains: srv.Domains, Senders: srv.Senders, Unsubscribe: srv.Unsubscribe, Mail: sender,
			AssetsURL: cfg.PublicBaseURL, Limits: sendLimits(cfg), Slicing: slicing(cfg),
			LinkSafety: srv.LinkSafety, Alert: alerts.Notify, Log: log.With("component", "sending")}
		// Each form adds at most FORM_DAILY_SIGNUP_LIMIT new contacts a day
		// (MG-92); reaching it emails the owner from notices@ and
		// OPS_ALERT_EMAIL, once a day per form.
		srv.Signups = &signups.Service{DB: pool, Forms: srv.Forms, Settings: &auth.Service{DB: pool},
			Domains: srv.Domains, Senders: srv.Senders, Mail: sender, DailyCap: formDailyCap(cfg),
			CapNotices: &signups.CapNotices{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "notices@" + cfg.SystemSendingDomain},
				Alert: alerts.Notify, Log: log.With("component", "signups")}}
		// A suspension emails the owner, with ABUSE_EMAIL for appeals, and
		// OPS_ALERT_EMAIL.
		srv.Admin = &admin.Service{DB: pool, Sending: srv.Sending, Limits: sendLimits(cfg), Warning: warning(cfg),
			Log: log.With("component", "admin"),
			Alert: &sending.OpsAlert{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "alerts@" + cfg.SystemSendingDomain},
				To: cfg.OpsAlertEmail, Abuse: cfg.AbuseEmail, AppURL: cfg.PublicBaseURL, Log: log.With("component", "admin")}}
		// Payments someone has to refund or cancel by hand go to OPS_ALERT_EMAIL.
		srv.Billing.Alert = (&sending.OpsAlert{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "alerts@" + cfg.SystemSendingDomain},
			To: cfg.OpsAlertEmail, Log: log.With("component", "billing")}).Notify
		// With a send queue, the API puts batches on it, since only the
		// API's role may send to it. Without one, the worker does it all.
		if cfg.SendQueueURL != "" {
			awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
			if err != nil {
				return fmt.Errorf("load AWS config: %w", err)
			}
			p := newPipeline(cfg, pool, sender, log)
			go p.RunDispatcher(ctx, &sending.SQSQueue{SQS: sqs.NewFromConfig(awsCfg), URL: cfg.SendQueueURL}, dispatchEvery)
		}
		if cfg.SystemSendingDomain == "" {
			log.Warn("SYSTEM_SENDING_DOMAIN is not set; sign-up and sign-in will answer 503")
		} else {
			srv.Auth = &auth.Service{
				DB:   pool,
				Mail: sender,
				From: mail.Address{Name: "mailgoose", Email: "signin@" + cfg.SystemSendingDomain},
				// Production keys start mg_live_; staging and local ones mg_test_.
				LiveKeys: cfg.AppEnv == "prod",
				// New accounts wait for review per SIGNUP_REVIEW, and
				// OPS_ALERT_EMAIL hears of each (MG-66).
				SignupReview: cfg.SignupReview,
				OnWaiting:    srv.Admin.Alert.SignupWaiting,
				// New accounts start in test mode per
				// NEW_ACCOUNTS_TEST_MODE (MG-80).
				NewAccountSending: newAccountSending(cfg),
				Log:               log,
			}
			// Test addresses' confirm links come from the same sender as
			// sign-in codes (MG-80).
			srv.TestAddresses = &testmode.Service{DB: pool, Mail: sender,
				From: mail.Address{Name: "mailgoose", Email: "signin@" + cfg.SystemSendingDomain}}
			// So do sender addresses' (MG-85).
			srv.SenderAddresses = &senders.Service{DB: pool, Mail: sender,
				From: mail.Address{Name: "mailgoose", Email: "signin@" + cfg.SystemSendingDomain}}
		}

		if cfg.MigrateOnStart {
			if err := migrateUp(ctx, log, pool); err != nil {
				return err
			}
		}
		// Pending domains are re-checked here rather than in the worker,
		// because only the API's role may read SES identities.
		go srv.Domains.RecheckLoop(ctx, time.Minute)
		go mailchimpEmails.Run(ctx, log.With("job", "mailchimp-emails"), 5*time.Second)
		go mailchimpFetches.Run(ctx, log.With("job", "mailchimp-fetches"), 5*time.Second)
	} else {
		log.Warn("no database configured; /readyz will report unavailable and idempotency keys stay in memory")
	}

	return api.ListenAndServe(ctx, log, ":"+strconv.Itoa(cfg.Port), srv.Handler())
}

// newAccountSending is the sending mode new accounts start in (MG-80).
func newAccountSending(cfg config.Config) string {
	if cfg.NewAccountsTestMode {
		return auth.SendingTest
	}
	return auth.SendingFull
}

// newLinkSafety is the link safety check (MG-64): Google Web Risk with
// WEB_RISK_API_KEY. Without a key, a local server uses a fake that lists
// Google's test pages, so the check can be tried; anywhere else links
// aren't looked up, and the check says so.
func newLinkSafety(cfg config.Config, log *slog.Logger) *linkrisk.Checker {
	c := &linkrisk.Checker{Log: log.With("component", "linkrisk")}
	switch {
	case cfg.WebRiskAPIKey != "":
		c.Lookup = &linkrisk.WebRisk{Key: cfg.WebRiskAPIKey}
	case cfg.AppEnv == "local":
		f := &linkrisk.Fake{}
		f.List("https://testsafebrowsing.appspot.com/s/malware.html", linkrisk.Malware)
		f.List("https://testsafebrowsing.appspot.com/s/phishing.html", linkrisk.SocialEngineering)
		f.List("https://testsafebrowsing.appspot.com/s/unwanted.html", linkrisk.UnwantedSoftware)
		c.Lookup = f
		log.Info("WEB_RISK_API_KEY is not set; the link safety check uses a fake that lists only Google's test pages")
	default:
		log.Warn("WEB_RISK_API_KEY is not set; links aren't checked for phishing or malware")
	}
	return c
}

// newImages builds the image store (DES-5): the S3 bucket behind the CDN
// (or, without IMAGES_BASE_URL, served by the API through presigned
// redirects), or a local directory the API serves itself at /images/.
func newImages(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*images.Service, http.Handler, error) {
	svc := &images.Service{DB: pool, BaseURL: cfg.Images.BaseURL}
	switch {
	case cfg.Images.Bucket != "":
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			return nil, nil, fmt.Errorf("load AWS config: %w", err)
		}
		bucket := &images.S3{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.Images.Bucket, Log: log}
		svc.Store = bucket
		if cfg.Images.ServedByAPI {
			// No CDN (staging while AWS withholds CloudFront).
			log.Info("serving images from the bucket through presigned redirects", "url", cfg.Images.BaseURL)
		}
		// The API serves /images/ by presigned redirects with or without a
		// CDN: images uploaded before the CDN was turned on keep their API
		// URLs, which sent emails already point at.
		return svc, bucket.Handler(), nil
	case cfg.Images.Dir != "":
		dir := &images.Dir{Path: cfg.Images.Dir}
		svc.Store = dir
		log.Info("storing images in a local directory", "dir", cfg.Images.Dir, "url", cfg.Images.BaseURL)
		return svc, dir.Handler(), nil
	default:
		log.Warn("IMAGES_BUCKET is not set; image uploads will answer 503")
		return nil, nil, nil
	}
}

// newDomains builds the sending-domains service: real SES and DNS, or with
// MAIL_SENDER=fake an in-memory SES and a DNS that answers every record, so
// local domains verify without touching AWS.
func newDomains(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*domains.Service, error) {
	tags, err := domains.ParseTags(cfg.SESIdentityTag)
	if err != nil {
		return nil, err
	}
	svc := &domains.Service{
		DB:               pool,
		Region:           cfg.AWSRegion,
		IdentityTags:     tags,
		ConfigurationSet: cfg.SESConfigurationSet,
		Reserved:         []string{"mailgoose.app"},
		Log:              log,
	}
	if cfg.SystemSendingDomain != "" {
		svc.Reserved = append(svc.Reserved, cfg.SystemSendingDomain)
	}
	// No account may verify the shared sending domain as its own (MG-85).
	if cfg.SharedSendingDomain != "" {
		svc.Reserved = append(svc.Reserved, cfg.SharedSendingDomain)
	}
	if cfg.MailSender == "fake" {
		svc.SES = &domains.FakeSES{}
		svc.DNS = domains.LocalDNS{Region: cfg.AWSRegion}
		return svc, nil
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	svc.SES = sesv2.NewFromConfig(awsCfg)
	svc.DNS = net.DefaultResolver
	return svc, nil
}

// sendQueueVisibility is the send queue's visibility timeout in
// infra/modules/stack.
const sendQueueVisibility = 120 * time.Second

func runWorker(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log = log.With("env", cfg.AppEnv)
	log.Info("starting worker", "version", version.Get().Version)

	queues := []worker.Queue{
		// A batch shares the global send rate with every other worker, so
		// it can take longer than the queue's 120-second visibility timeout
		// (infra/modules/stack); the worker keeps extending it.
		{Name: "send", URL: cfg.SendQueueURL, Handler: worker.NotImplemented(), MaxMessages: 1, Visibility: sendQueueVisibility},
		{Name: "ses-events", URL: cfg.SESEventsQueueURL, Handler: worker.NotImplemented()},
	}

	w := &worker.Worker{Queues: queues, Log: log}
	if cfg.SendQueueURL != "" || cfg.SESEventsQueueURL != "" {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			return fmt.Errorf("load AWS config: %w", err)
		}
		w.SQS = sqs.NewFromConfig(awsCfg)
	}

	// CSV imports wait in Postgres, not SQS, so they need no queue.
	if !cfg.Database.Configured() {
		log.Warn("no database configured; CSV imports and sending won't run")
		return w.Run(ctx)
	}
	pool, err := openDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	sender, err := mail.New(ctx, cfg)
	if err != nil {
		return err
	}
	sender = guardSender(cfg, pool, sender)
	// Deliveries, bounces and complaints from SES.
	alert, notices := healthAlerts(cfg, sender, log)
	events := &sesevents.Service{DB: pool, Log: log.With("queue", "ses-events"), Alert: alert.AutoPaused,
		Throttled: notices.Throttled, Warning: warning(cfg)}
	queues[1].Handler = worker.HandlerFunc(events.SQSHandler())
	if cfg.MailSender == "fake" && cfg.SESEventsQueueURL == "" {
		// No SES (local): mail to SES's mailbox simulator gets its events
		// all the same, so bounces and complaints can be tried end to end.
		sender = &mail.Simulator{Sender: sender, Events: func(ctx context.Context, body []byte) {
			if err := events.Handle(ctx, body); err != nil {
				log.ErrorContext(ctx, "simulated SES event failed", "err", err)
			}
		}}
	}
	p := newPipeline(cfg, pool, sender, log)
	// One handler takes one batch at a time, at the configured rate.
	queues[0].Handler = worker.HandlerFunc(p.SQSHandler())

	var wg sync.WaitGroup
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	prices, err := billing.ParsePrices(cfg.Stripe.PlanPrices)
	if err != nil {
		return err
	}
	imports := &contacts.Service{DB: pool, Prices: prices}
	run(func() { imports.RunImports(ctx, log.With("job", "import"), 2*time.Second) })
	// Automations (MG-140): events start runs and due runs move on, every
	// 2 seconds; like imports, they wait in Postgres, not SQS. Send steps
	// queue their copies into the send pipeline, and owners hear from
	// notices@ when an automation is waiting for credits (MG-141).
	runner := &automations.Service{DB: pool, Copies: sending.AutomationCopies{}, CreditsNotice: notices.WaitingForCredits}
	run(func() { runner.Run(ctx, log.With("job", "automations"), automations.RunEvery) })
	// Scheduled campaigns start within 15 seconds of their time.
	run(func() { sending.RunScheduler(ctx, pool, 15*time.Second, log.With("job", "schedule")) })
	// Raw events are kept 12 months (REP-5); checked hourly.
	pruner := &reports.Service{DB: pool}
	run(func() { pruner.RunPruner(ctx, time.Hour, log.With("job", "prune")) })
	// Plan units follow contact counts, and expired credits are written
	// off (MG-40), hourly.
	jobs, err := newBilling(cfg, pool, log.With("job", "billing"))
	if err != nil {
		return err
	}
	run(func() { jobs.RunJobs(ctx, time.Hour, log.With("job", "billing")) })
	// Sign-up IPs are kept 90 days, for the sign-up review (MG-66); checked
	// hourly.
	run(func() { auth.RunSignupIPPruner(ctx, pool, time.Hour, log.With("job", "signup-ips")) })
	// The daily abuse digest to the ops address (MG-67), at
	// ABUSE_DIGEST_HOUR UTC; checked every few minutes, sent once a day
	// across tasks.
	if cfg.OpsAlertEmail != "" {
		digest := &sending.DigestJob{DB: pool, Alert: alert, Hour: cfg.AbuseDigestHour, Warning: warning(cfg),
			Log: log.With("job", "abuse-digest")}
		run(func() { digest.Run(ctx, sending.DigestEvery) })
	} else {
		log.Info("no OPS_ALERT_EMAIL; the daily abuse digest is off")
	}
	if cfg.SendQueueURL == "" {
		// No SQS (local): the worker dispatches too, into a queue in memory.
		log.Info("no send queue configured; sending through an in-process queue")
		local := &sending.LocalQueue{Pipeline: p, Log: log}
		run(func() { local.Run(ctx) })
		run(func() { p.RunDispatcher(ctx, local, dispatchEvery) })
	}
	err = w.Run(ctx)
	wg.Wait()
	return err
}

// dispatchEvery is how often due campaigns are batched.
const dispatchEvery = 2 * time.Second

// guardSender checks every message before it goes out: it must be system
// mail or a confirmation from the system sending domain (never a test send
// or a campaign, MG-90), or from a domain its account verified in this
// environment, or from the shared sending domain as its own account's slug
// with Reply-To addresses that account verified (MG-85). Staging and prod
// share one AWS account and SES ignores tag conditions on sends, so this
// check, not IAM, keeps each environment to its own identities (decisions,
// 2026-11-20).
func guardSender(cfg config.Config, pool *pgxpool.Pool, sender mail.Sender) mail.Sender {
	verified := &domains.Service{DB: pool}
	shared := &senders.Resolver{DB: pool, Domains: verified, Shared: cfg.SharedSendingDomain}
	return &mail.Guard{Sender: sender, System: cfg.SystemSendingDomain,
		Verified: verified.RequireVerifiedFrom,
		Shared:   cfg.SharedSendingDomain, SharedSender: shared.CheckShared}
}

func newPipeline(cfg config.Config, pool *pgxpool.Pool, sender mail.Sender, log *slog.Logger) *sending.Pipeline {
	// A new account's slice that goes over the limits is reported like a
	// campaign's bounces and complaints (MG-62).
	alert, notices := healthAlerts(cfg, sender, log)
	return &sending.Pipeline{
		DB:          pool,
		Mail:        sender,
		Unsubscribe: &unsubscribe.Service{DB: pool},
		BaseURL:     cfg.PublicBaseURL,
		Limits:      sendLimits(cfg),
		Slicing:     slicing(cfg),
		Warning:     warning(cfg),
		Health: func(ctx context.Context, h sending.Health) {
			if h.Pause != nil {
				alert.AutoPaused(ctx, *h.Pause)
			}
			if h.Throttle != nil {
				notices.Throttled(ctx, *h.Throttle)
			}
		},
		Log: log.With("job", "send"),
	}
}

// healthAlerts tell the ops address about automatic pauses and throttles
// (CMP-6, MG-61), and owners about throttles, from notices@.
func healthAlerts(cfg config.Config, sender mail.Sender, log *slog.Logger) (*sending.OpsAlert, *sending.Notices) {
	alert := &sending.OpsAlert{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "alerts@" + cfg.SystemSendingDomain},
		To: cfg.OpsAlertEmail, Abuse: cfg.AbuseEmail, AppURL: cfg.PublicBaseURL, Log: log.With("job", "health")}
	notices := &sending.Notices{Mail: sender, From: mail.Address{Name: "mailgoose", Email: "notices@" + cfg.SystemSendingDomain},
		NewDaily: cfg.NewAccountDailySendLimit, Ops: alert, Log: log.With("job", "health")}
	return alert, notices
}

// formDailyCap is signups.Service.DailyCap for FORM_DAILY_SIGNUP_LIMIT,
// whose 0 means no cap.
func formDailyCap(cfg config.Config) int {
	if cfg.FormDailySignupLimit == 0 {
		return -1
	}
	return cfg.FormDailySignupLimit
}

func warning(cfg config.Config) sending.Warning {
	return sending.Warning{ComplaintsPer10k: cfg.EarlyWarningComplaintsPer10k, HardBouncesPer10k: cfg.EarlyWarningHardBouncesPer10k}
}

func slicing(cfg config.Config) sending.Slicing {
	return sending.Slicing{Percent: cfg.SlicePercent, Min: cfg.SliceMin, Wait: cfg.SliceWait}
}

func sendLimits(cfg config.Config) sending.Limits {
	return sending.Limits{
		PerSecond: cfg.SendRatePerSecond,
		Daily:     cfg.AccountDailySendLimit,
		NewDaily:  cfg.NewAccountDailySendLimit,
		FreeDaily: cfg.FreeDailySendLimit,
		// MG-98: with shared sending on, an account without a domain of
		// its own doesn't grow past NewDaily.
		SharedDomain: cfg.SharedSendingDomain != "",
		// The platform cap (MG-87); only the dispatcher reads it.
		PlatformDaily: cfg.PlatformDailySendLimit,
	}
}

// newAdminCmd makes and unmakes mailgoose admins (OPS-6). It needs the
// database, so only someone who can run the server (the ECS task, or the
// owner's machine) can grant the role; there is no API for it.
func newAdminCmd(log *slog.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Grant or revoke the admin role",
	}
	var reason string
	set := func(grant bool) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			pool, err := openDB(ctx, cfg)
			if err != nil {
				return err
			}
			defer pool.Close()
			svc := &admin.Service{DB: pool, Log: log.With("component", "admin")}
			if err := svc.SetAdmin(ctx, admin.Server, args[0], grant, reason); err != nil {
				return err
			}
			if grant {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is an admin now.\n", args[0])
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s isn't an admin any more.\n", args[0])
			}
			return nil
		}
	}
	grant := &cobra.Command{
		Use:   "grant <email> --reason <why>",
		Short: "Make the person with this address an admin",
		Args:  cobra.ExactArgs(1),
		RunE:  set(true),
	}
	revoke := &cobra.Command{
		Use:   "revoke <email> --reason <why>",
		Short: "Stop the person with this address being an admin",
		Args:  cobra.ExactArgs(1),
		RunE:  set(false),
	}
	for _, c := range []*cobra.Command{grant, revoke} {
		c.Flags().StringVar(&reason, "reason", "", "why (logged)")
	}
	cmd.AddCommand(grant, revoke)
	return cmd
}

func newMigrateCmd(log *slog.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Apply or inspect database migrations",
	}
	withMigrator := func(fn func(context.Context, *db.Migrator) error) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			pool, err := openDB(ctx, cfg)
			if err != nil {
				return err
			}
			defer pool.Close()
			m, err := db.NewMigrator(pool)
			if err != nil {
				return err
			}
			defer func() { _ = m.Close() }()
			return fn(ctx, m)
		}
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "up",
			Short: "Apply every pending migration",
			Args:  cobra.NoArgs,
			RunE: withMigrator(func(ctx context.Context, m *db.Migrator) error {
				applied, err := m.Up(ctx)
				log.Info("migrations applied", "versions", applied)
				return err
			}),
		},
		&cobra.Command{
			Use:   "down",
			Short: "Roll back the most recent migration",
			Args:  cobra.NoArgs,
			RunE: withMigrator(func(ctx context.Context, m *db.Migrator) error {
				undone, err := m.Down(ctx)
				log.Info("migration rolled back", "versions", undone)
				return err
			}),
		},
		&cobra.Command{
			Use:   "status",
			Short: "List migrations and whether each is applied",
			Args:  cobra.NoArgs,
			RunE: withMigrator(func(ctx context.Context, m *db.Migrator) error {
				status, err := m.Status(ctx)
				if err != nil {
					return err
				}
				for _, s := range status {
					fmt.Printf("%05d  %-8s  %s\n", s.Source.Version, s.State, s.Source.Path)
				}
				return nil
			}),
		},
	)
	return cmd
}

func openDB(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	var src db.CredentialSource
	if cfg.Database.UsesSecret() {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.AWSRegion))
		if err != nil {
			return nil, fmt.Errorf("load AWS config: %w", err)
		}
		src = db.SecretsManagerSource{Client: secretsmanager.NewFromConfig(awsCfg), SecretID: cfg.Database.SecretARN}
	}
	return db.Open(ctx, cfg.Database, src)
}

func migrateUp(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool) error {
	m, err := db.NewMigrator(pool)
	if err != nil {
		return err
	}
	defer func() { _ = m.Close() }()
	applied, err := m.Up(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if len(applied) > 0 {
		log.Info("migrations applied", "versions", applied)
	}
	return nil
}

// newBilling sells the paid plan and credit packs (BIL-3, BIL-4). Without
// Stripe keys, or with keys this environment mustn't use, billing answers
// 503 and the log says why; the rest of the API runs as usual.
func newBilling(cfg config.Config, pool *pgxpool.Pool, log *slog.Logger) (*billing.Service, error) {
	packs, err := billing.ParsePacks(cfg.Stripe.Packs)
	if err != nil {
		return nil, err
	}
	prices, err := billing.ParsePrices(cfg.Stripe.PlanPrices)
	if err != nil {
		return nil, err
	}
	b := &billing.Service{DB: pool, Packs: packs, Prices: prices, BaseURL: cfg.PublicBaseURL, Log: log}
	switch {
	case cfg.Stripe.Enabled():
		b.Stripe = &billing.Client{SecretKey: cfg.Stripe.SecretKey}
		b.WebhookSecret = cfg.Stripe.WebhookSecret
	case cfg.Stripe.Problem != "":
		log.Warn("billing is off", "reason", cfg.Stripe.Problem)
	default:
		log.Info("billing is off: no STRIPE_SECRET_KEY")
	}
	return b, nil
}
