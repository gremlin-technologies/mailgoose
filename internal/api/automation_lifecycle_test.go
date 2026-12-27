package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gremlin-technologies/mailgoose/internal/auth"
)

// readyDraft sends the test's email (st_send01), waits a day (st_wait01)
// and sends it again (st_send02).
const readyDraft = `{"draft_version":1,"definition":{"trigger":{"type":"tag_added","tag_id":"TAG"},"reentry":false,"steps":[
	{"id":"st_send01","type":"send_email","email_id":"EMAIL"},
	{"id":"st_wait01","type":"wait","amount":1,"unit":"days"},
	{"id":"st_send02","type":"send_email","email_id":"EMAIL"}]}}`

// readyAutomation is an automation (addedAutomation) that can be turned
// on: readyDraft, with the email and account ready to send
// (readyCampaign), at draft_version 2.
func readyAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	readyCampaign(t, h)
	addedAutomation(t, h)
	if rec := do(t, h, bearer(automationSubPath(http.MethodPut, "/definition", readyDraft))(t)); rec.Code != http.StatusOK {
		t.Fatalf("ready automation: %d %s", rec.Code, rec.Body)
	}
}

// automationAction is a POST to one of the test's automation's actions.
func automationAction(action, body string) func(*testing.T) *http.Request {
	return automationSubPath(http.MethodPost, "/"+action, body)
}

// confirmedAutomation is action with the code kept by summarizedAutomation.
func confirmedAutomation(action string) func(*testing.T) *http.Request {
	return func(t *testing.T) *http.Request {
		code, _ := launchCodes.Load(t)
		s, _ := code.(string)
		return automationAction(action, `{"confirm":"`+s+`"}`)(t)
	}
}

// summarizedFor asks for action's summary and keeps its code.
func summarizedFor(t *testing.T, h http.Handler, action string) {
	t.Helper()
	rec := do(t, h, bearer(automationAction(action, ""))(t))
	if rec.Code != http.StatusConflict {
		t.Fatalf("%s summary: %d %s", action, rec.Code, rec.Body)
	}
	launchCodes.Store(t, launchCode(t, rec))
	t.Cleanup(func() { launchCodes.Delete(t) })
}

// summarizedAutomation is readyAutomation with its turn-on summary asked
// for.
func summarizedAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	readyAutomation(t, h)
	summarizedFor(t, h, "activate")
}

// liveAutomation is readyAutomation turned on.
func liveAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	summarizedAutomation(t, h)
	if rec := do(t, h, bearer(confirmedAutomation("activate"))(t)); rec.Code != http.StatusOK {
		t.Fatalf("turn on: %d %s\n%s", rec.Code, rec.Body, storedCode(t))
	}
}

// storedCode describes, for a failed confirm, the code row the server
// holds for the test's automation against the code the test kept, so a
// rare wrong-code refusal on CI shows its cause (MG-162): a second
// summary (a newer created_at, or another action), or a code the test
// never stored.
func storedCode(t *testing.T) string {
	t.Helper()
	id, _ := addedAutomations.Load(t)
	kept, _ := launchCodes.Load(t)
	v, _ := testDBs.Load(t)
	db, _ := v.(*pgxpool.Pool)
	idStr, _ := id.(string)
	keptStr, _ := kept.(string)
	if db == nil {
		return "stored code: no test database"
	}
	var action, created string
	var hash []byte
	var draftVersion, attempts int
	err := db.QueryRow(t.Context(), `
		SELECT action, code_hash, draft_version, attempts, created_at::text
		FROM automation_confirm_codes WHERE automation_id = $1`, idStr).
		Scan(&action, &hash, &draftVersion, &attempts, &created)
	if err != nil {
		return "stored code: " + err.Error()
	}
	norm := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(keptStr))
	sum := sha256.Sum256([]byte("mailgoose-launch\x00" + idStr + "\x00" + norm))
	return fmt.Sprintf("stored code for automation %s: action %s, draft_version %d, attempts %d, created %s; kept code %q matches it: %t",
		idStr, action, draftVersion, attempts, created, keptStr, string(sum[:]) == string(hash))
}

// changedAutomation is liveAutomation with st_send02 removed from its
// draft (draft_version 3).
func changedAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	liveAutomation(t, h)
	if rec := do(t, h, bearer(automationSubPath(http.MethodDelete, "/steps/st_send02?draft_version=2", ""))(t)); rec.Code != http.StatusOK {
		t.Fatalf("remove step: %d %s", rec.Code, rec.Body)
	}
}

// brokenAutomation is liveAutomation with a send step that has no email
// added to its draft.
func brokenAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	liveAutomation(t, h)
	if rec := do(t, h, bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"send_email"}}`))(t)); rec.Code != http.StatusCreated {
		t.Fatalf("add step: %d %s", rec.Code, rec.Body)
	}
}

// changedSummarized is changedAutomation with its publish summary asked for.
func changedSummarized(t *testing.T, h http.Handler) {
	t.Helper()
	changedAutomation(t, h)
	summarizedFor(t, h, "publish")
}

// pausedAutomation is liveAutomation paused.
func pausedAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	liveAutomation(t, h)
	if rec := do(t, h, bearer(automationAction("pause", ""))(t)); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
}

// pausedChanged is changedAutomation paused.
func pausedChanged(t *testing.T, h http.Handler) {
	t.Helper()
	changedAutomation(t, h)
	if rec := do(t, h, bearer(automationAction("pause", ""))(t)); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
}

// pausedBroken is brokenAutomation paused.
func pausedBroken(t *testing.T, h http.Handler) {
	t.Helper()
	brokenAutomation(t, h)
	if rec := do(t, h, bearer(automationAction("pause", ""))(t)); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
}

type lifecycleAutomation struct {
	ID                    string  `json:"id"`
	Status                string  `json:"status"`
	PausedReason          *string `json:"paused_reason"`
	DraftVersion          int     `json:"draft_version"`
	LiveVersion           *int    `json:"live_version"`
	HasUnpublishedChanges bool    `json:"has_unpublished_changes"`
	SendSteps             []struct {
		StepID       string `json:"step_id"`
		CampaignID   string `json:"campaign_id"`
		EmailVersion int    `json:"email_version"`
		Changed      bool   `json:"email_changed_since_publish"`
	} `json:"send_steps"`
}

func getLifecycle(t *testing.T, h http.Handler) lifecycleAutomation {
	t.Helper()
	rec := do(t, h, bearer(automationPath(http.MethodGet, ""))(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	var a lifecycleAutomation
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// backingStatuses is each send step's backing campaign status, by step.
func backingStatuses(t *testing.T, db *pgxpool.Pool, automationID string) map[string]string {
	t.Helper()
	rows, err := db.Query(t.Context(), `
		SELECT s.step_id, c.status FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		WHERE s.automation_id = $1`, automationID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var step, status string
		if err := rows.Scan(&step, &status); err != nil {
			t.Fatal(err)
		}
		out[step] = status
	}
	return out
}

func TestAutomationLifecycle(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	readyAutomation(t, h)
	v, _ := testDBs.Load(t)
	db := v.(*pgxpool.Pool)
	id, _ := addedAutomations.Load(t)
	aid := id.(string)

	// A draft has no live version, so nothing to publish or discard.
	if a := getLifecycle(t, h); a.HasUnpublishedChanges || len(a.SendSteps) != 0 {
		t.Errorf("draft: %+v", a)
	}
	for _, action := range []string{"publish", "resume", "pause", "discard-changes"} {
		if rec := do(t, h, bearer(automationAction(action, ""))(t)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"automation_status"`) {
			t.Errorf("%s a draft: %d %s", action, rec.Code, rec.Body)
		}
	}

	// Without a code: the summary, and nothing changes.
	rec := do(t, h, bearer(automationAction("activate", ""))(t))
	if rec.Code != http.StatusConflict {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{`"action":"activate"`, `"step_id":"st_send01"`, `"step_id":"st_send02"`,
		`"longest_path":{`, `"wait_minutes":1440`, `"from":{"email":"hello@patsbakery.com"`, "Show this summary to the person"} {
		if !strings.Contains(body, want) {
			t.Errorf("summary lacks %s: %s", want, body)
		}
	}
	code := launchCode(t, rec)
	if a := getLifecycle(t, h); a.Status != "draft" {
		t.Errorf("after the summary: %+v", a)
	}

	// A wrong code changes nothing.
	if rec := do(t, h, bearer(automationAction("activate", `{"confirm":"WRNG-CODE"}`))(t)); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), `"invalid_confirmation"`) {
		t.Errorf("wrong code: %d %s", rec.Code, rec.Body)
	}

	// With the code: version 1 goes live, each send step's email fixed.
	rec = do(t, h, bearer(automationAction("activate", `{"confirm":"`+code+`"}`))(t))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"published":true`) || !strings.Contains(rec.Body.String(), `"version":1`) {
		t.Fatalf("turn on: %d %s", rec.Code, rec.Body)
	}
	a := getLifecycle(t, h)
	if a.Status != "active" || a.LiveVersion == nil || *a.LiveVersion != 1 || a.HasUnpublishedChanges || len(a.SendSteps) != 2 {
		t.Fatalf("turned on: %+v", a)
	}
	for _, s := range a.SendSteps {
		if s.Changed || s.CampaignID == "" {
			t.Errorf("send step: %+v", s)
		}
	}
	var versions int
	if err := db.QueryRow(t.Context(), `SELECT count(*) FROM automation_versions WHERE automation_id = $1`, aid).Scan(&versions); err != nil || versions != 1 {
		t.Errorf("versions: %d %v", versions, err)
	}
	var snapshotted int
	if err := db.QueryRow(t.Context(), `
		SELECT count(*) FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		WHERE s.automation_id = $1 AND c.status = 'sending' AND c.launch ? 'email_version' AND c.launch ? 'template'`,
		aid).Scan(&snapshotted); err != nil || snapshotted != 2 {
		t.Errorf("backing campaigns with a snapshot: %d %v", snapshotted, err)
	}
	// The code is used up.
	if rec := do(t, h, bearer(automationAction("activate", `{"confirm":"`+code+`"}`))(t)); rec.Code != http.StatusConflict {
		t.Errorf("again: %d %s", rec.Code, rec.Body)
	}
	// Nothing changed, so nothing to publish.
	if rec := do(t, h, bearer(automationAction("publish", ""))(t)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"no_changes"`) {
		t.Errorf("publish nothing: %d %s", rec.Code, rec.Body)
	}

	// Editing the email marks the send steps, not the draft.
	if _, err := db.Exec(t.Context(), `UPDATE emails SET version = version + 1 WHERE id = (SELECT (c.launch->>'email_id')::uuid
		FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id WHERE s.automation_id = $1 LIMIT 1)`, aid); err != nil {
		t.Fatal(err)
	}
	a = getLifecycle(t, h)
	if a.HasUnpublishedChanges || len(a.SendSteps) != 2 || !a.SendSteps[0].Changed || !a.SendSteps[1].Changed {
		t.Errorf("email edited: %+v", a)
	}

	// Editing the live automation changes only its draft.
	if rec := do(t, h, bearer(automationSubPath(http.MethodDelete, "/steps/st_send02?draft_version=2", ""))(t)); rec.Code != http.StatusOK {
		t.Fatalf("remove step: %d %s", rec.Code, rec.Body)
	}
	a = getLifecycle(t, h)
	if !a.HasUnpublishedChanges || len(a.SendSteps) != 2 || *a.LiveVersion != 1 {
		t.Errorf("draft edited: %+v", a)
	}

	// Runs: one on the removed step, one on the wait, one finished there.
	if _, err := db.Exec(t.Context(), `
		INSERT INTO automation_runs (account_id, automation_id, version, status, step_id, due_at, started_at, ended_at)
		SELECT a.account_id, a.id, 1, x.status, x.step, now() + interval '1 day', now(), x.ended
		FROM automations a, (VALUES ('active', 'st_send02', NULL::timestamptz), ('active', 'st_wait01', NULL), ('completed', 'st_send02', now())) x(status, step, ended)
		WHERE a.id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	rec = do(t, h, bearer(automationAction("publish", ""))(t))
	if rec.Code != http.StatusConflict {
		t.Fatalf("publish summary: %d %s", rec.Code, rec.Body)
	}
	for _, want := range []string{`"removed_steps":["st_send02"]`, `"runs_ending":1`, `"runs_active":2`, "ends 1 run on removed steps"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("publish summary lacks %s: %s", want, rec.Body)
		}
	}
	code = launchCode(t, rec)
	rec = do(t, h, bearer(automationAction("publish", `{"confirm":"`+code+`"}`))(t))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":2`) || !strings.Contains(rec.Body.String(), `"runs_ended":1`) {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body)
	}
	rows, err := db.Query(t.Context(), `SELECT step_id || ':' || status || ':' || coalesce(end_reason, '') || ':' || version
		FROM automation_runs WHERE automation_id = $1`, aid)
	if err != nil {
		t.Fatal(err)
	}
	var runs []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, s)
	}
	rows.Close()
	slices.Sort(runs)
	if want := []string{"st_send02:completed::1", "st_send02:exited:step_removed:1", "st_wait01:active::2"}; !slices.Equal(runs, want) {
		t.Errorf("runs: %v, want %v", runs, want)
	}
	a = getLifecycle(t, h)
	if a.HasUnpublishedChanges || len(a.SendSteps) != 1 || a.SendSteps[0].StepID != "st_send01" || a.SendSteps[0].Changed {
		t.Errorf("published: %+v", a)
	}
	if st := backingStatuses(t, db, aid); st["st_send01"] != "sending" || st["st_send02"] != "cancelled" {
		t.Errorf("backing campaigns: %v", st)
	}

	// Pause holds the backing campaigns; pausing again changes nothing.
	for range 2 {
		rec = do(t, h, bearer(automationAction("pause", ""))(t))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"paused"`) || !strings.Contains(rec.Body.String(), `"paused_reason":null`) {
			t.Fatalf("pause: %d %s", rec.Code, rec.Body)
		}
	}
	if st := backingStatuses(t, db, aid); st["st_send01"] != "paused" {
		t.Errorf("paused backing campaigns: %v", st)
	}
	if rec := do(t, h, bearer(automationAction("activate", ""))(t)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"automation_status"`) {
		t.Errorf("turn on a paused automation: %d %s", rec.Code, rec.Body)
	}

	// Discard puts the draft back.
	if rec := do(t, h, bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":3,"step":{"type":"wait","amount":2}}`))(t)); rec.Code != http.StatusCreated {
		t.Fatalf("add step: %d %s", rec.Code, rec.Body)
	}
	if a := getLifecycle(t, h); !a.HasUnpublishedChanges {
		t.Errorf("changed: %+v", a)
	}
	rec = do(t, h, bearer(automationAction("discard-changes", ""))(t))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"has_unpublished_changes":false`) || !strings.Contains(rec.Body.String(), `"draft_version":5`) {
		t.Errorf("discard: %d %s", rec.Code, rec.Body)
	}

	// With nothing to publish, resume needs no code.
	rec = do(t, h, bearer(automationAction("resume", ""))(t))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"published":false`) || !strings.Contains(rec.Body.String(), `"status":"active"`) {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	if st := backingStatuses(t, db, aid); st["st_send01"] != "sending" || st["st_send02"] != "cancelled" {
		t.Errorf("resumed backing campaigns: %v", st)
	}
	// Resuming an active automation changes nothing.
	if rec := do(t, h, bearer(automationAction("resume", ""))(t)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"published":false`) {
		t.Errorf("resume again: %d %s", rec.Code, rec.Body)
	}
}

// TestResumeWithChanges: resuming an automation whose draft changed while
// it was paused publishes them, after the same summary and code.
func TestResumeWithChanges(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	pausedChanged(t, h)
	rec := do(t, h, bearer(automationAction("resume", ""))(t))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"action":"resume"`) {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body)
	}
	// A code for resuming doesn't publish.
	code := launchCode(t, rec)
	if rec := do(t, h, bearer(automationAction("publish", `{"confirm":"`+code+`"}`))(t)); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("resume's code to publish: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, bearer(automationAction("resume", ""))(t))
	code = launchCode(t, rec)
	rec = do(t, h, bearer(automationAction("resume", `{"confirm":"`+code+`"}`))(t))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":2`) || !strings.Contains(rec.Body.String(), `"status":"active"`) {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
}

// TestPublishWhilePaused: publishing a paused automation keeps it paused,
// and clears a stopped loop the runner flagged (MG-140).
func TestPublishWhilePaused(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	pausedChanged(t, h)
	v, _ := testDBs.Load(t)
	id, _ := addedAutomations.Load(t)
	if _, err := v.(*pgxpool.Pool).Exec(t.Context(), `UPDATE automations SET loop_stopped_at = '2026-12-05T10:00:00Z' WHERE id = $1`,
		id.(string)); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, h, bearer(automationPath(http.MethodGet, ""))(t)); !strings.Contains(rec.Body.String(), `"loop_stopped_at":"2026-12-05T10:00:00Z"`) {
		t.Errorf("flagged: %d %s", rec.Code, rec.Body)
	}
	summarizedFor(t, h, "publish")
	rec := do(t, h, bearer(confirmedAutomation("publish"))(t))
	if rec.Code != http.StatusOK {
		t.Log(storedCode(t))
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"paused"`) ||
		!strings.Contains(rec.Body.String(), `"loop_stopped_at":null`) {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body)
	}
}

// TestAutomationProblemsNameSteps: an automation that can't go live lists
// each problem with its step.
func TestAutomationProblemsNameSteps(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	brokenAutomation(t, h)
	rec := do(t, h, bearer(automationAction("publish", ""))(t))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"not_ready"`) {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body)
	}
	var e struct {
		Error struct {
			Details struct {
				Problems []struct {
					StepID  *string `json:"step_id"`
					Code    string  `json:"code"`
					Message string  `json:"message"`
				} `json:"problems"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || len(e.Error.Details.Problems) == 0 {
		t.Fatalf("problems: %v %s", err, rec.Body)
	}
	for _, p := range e.Error.Details.Problems {
		if p.StepID == nil || !strings.HasPrefix(*p.StepID, "st_") || !strings.Contains(p.Message, *p.StepID) {
			t.Errorf("problem without its step: %+v", p)
		}
	}
}

// TestAutomationEmailProblems: a send step's email's own problems name the
// step that sends it.
func TestAutomationEmailProblems(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	emailInAutomation(t, h)
	rec := do(t, h, bearer(automationAction("activate", ""))(t))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"step_id":"st_`) || !strings.Contains(rec.Body.String(), "'s email") {
		t.Errorf("unready email: %d %s", rec.Code, rec.Body)
	}
}

// TestAutomationDraftKey: an API key limited to drafts can pause and
// discard changes, but not turn on, publish or resume.
func TestAutomationDraftKey(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	pausedChanged(t, h)
	// A draft key in the same account, in place of the full one.
	v, _ := testKeys.Load(t)
	var accountID, userID string
	if err := srv.DB.(*pgxpool.Pool).QueryRow(t.Context(), `SELECT account_id, created_by FROM api_keys WHERE id = $1`,
		v.(testKey).id).Scan(&accountID, &userID); err != nil {
		t.Fatal(err)
	}
	k, err := srv.Auth.CreateKey(t.Context(), accountID, userID, "drafts", auth.ScopeDraft)
	if err != nil {
		t.Fatal(err)
	}
	testKeys.Store(t, testKey{id: k.ID, secret: k.Secret})
	for _, action := range []string{"activate", "publish", "resume"} {
		rec := do(t, h, bearer(automationAction(action, ""))(t))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "insufficient_scope") {
			t.Errorf("%s: %d %s", action, rec.Code, rec.Body)
		}
	}
	if rec := do(t, h, bearer(automationAction("discard-changes", ""))(t)); rec.Code != http.StatusOK {
		t.Errorf("discard: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, bearer(automationAction("pause", ""))(t)); rec.Code != http.StatusOK {
		t.Errorf("pause: %d %s", rec.Code, rec.Body)
	}
}
