# mailgoose API reference

<!-- Generated from api/openapi.yaml by `make docs`. Don't edit it by hand. -->

Version 0.1.0. Every operation has a matching `mailgoose` CLI command, named under it. For a walk-through rather than a reference, run `mailgoose docs` or read [the agent guide](agent-guide.md).

One REST API shared by the web app, the CLI and AI agents. Every endpoint
here gets a matching `mailgoose` CLI command.

Conventions every endpoint follows:

- Errors use the `Error` schema: `{"error": {"code", "message", "hint"}}`,
  with a stable `code` to branch on.
- Lists take the `Limit` and `Cursor` parameters and return
  `{"data": [...], "next_cursor": "..." | null}`.
- Every response carries `X-Request-Id`.
- POST, PUT, PATCH and DELETE accept an `Idempotency-Key` header; a repeat
  within 24 hours returns the stored response with
  `Idempotent-Replayed: true`.
- Requests are rate limited per API key; responses carry `RateLimit-Limit`
  and `RateLimit-Remaining`, and a 429 carries `Retry-After`.

The web app signs in with emailed codes and a session cookie. Browser
requests that change something and carry no `Authorization` header must
come from the web app's own origin (a 403 `cross_origin_request`
otherwise). Everything else authenticates with an API key or CLI token:
API keys sent as bearer tokens, which the CLI reads from `MAILGOOSE_API_KEY`
or its config file. Operations marked `x-required-scope: full` refuse
draft-scope keys with a 403 `insufficient_scope`.

A suspended account (`account.suspension` on the session) has no API
keys or CLI logins; its owner can still sign in to the web app. Its
session may then read (GET) for 30 days after the suspension, to export
contacts and campaigns, and sign out; everything else is a 403
`account_suspended`, as is every read after the 30 days except the
session, `getAccount` and `whoami`.

Servers:

- Staging: `https://api.staging.mailgoose.app`
- Local: `http://localhost:8080`

## Contents

- [Health](#tag-health)
- [Signing in](#tag-auth)
- [Account](#tag-account)
- [API keys](#tag-api-keys)
- [Plan and billing](#tag-plan)
- [Credits](#tag-credits)
- [Sending domains](#tag-domains)
- [Contacts](#tag-contacts)
- [Tags](#tag-tags)
- [Contact fields](#tag-contact-fields)
- [Imports and exports](#tag-imports)
- [Images](#tag-images)
- [Emails](#tag-emails)
- [Campaigns](#tag-campaigns)
- [Automations](#tag-automations)
- [Signup forms](#tag-forms)
- [Operator tools (mailgoose staff only)](#tag-admin)
- [test-addresses](#tag-test-addresses)
- [sender-addresses](#tag-sender-addresses)
- [segments](#tag-segments)
- [Schemas](#schemas)

<a id="tag-health"></a>

## Health

<a id="op-gethealth"></a>

### Liveness check

`GET /healthz`

- Operation: `getHealth`
- CLI: `mailgoose status`

Says the process is up. The load balancer polls it, so it does not
check the database. The CLI's `mailgoose status` calls it.

Responses:

- `200`: The API is up. [Health](#schema-health)

<a id="op-getreadiness"></a>

### Readiness check

`GET /readyz`

- Operation: `getReadiness`

Like /healthz, and also checks that the database answers.

Responses:

- `200`: The API and its database are up. [Health](#schema-health)
- `503`: The database is not configured or not reachable. [Error](#schema-error)

<a id="tag-auth"></a>

## Signing in

<a id="op-createdevicelogin"></a>

### Start a CLI login

`POST /v1/device-logins`

- Operation: `createDeviceLogin`
- CLI: `mailgoose login`

Starts the device login that `mailgoose login` uses. Show the person
`user_code` and `verification_url`; they sign in to the web app and
approve the code there. Meanwhile poll `pollDeviceLogin` with
`device_code` every `interval` seconds. The request expires after
`expires_in` seconds (10 minutes).

Request body (`application/json`, optional): [CreateDeviceLoginRequest](#schema-createdeviceloginrequest)

Responses:

- `201`: The request. [DeviceLoginStart](#schema-deviceloginstart)
- `400`: The request is malformed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-polldevicelogin"></a>

### Collect a CLI login token

`POST /v1/device-logins/token`

- Operation: `pollDeviceLogin`
- CLI: `mailgoose login`

Polled by `mailgoose login`. Answers 202 while the request awaits
approval, and 200 with a full-scope CLI token (`mg_cli_…`) once it's
approved; the token is given out only once. A denied request is a 403
`device_login_denied`; an expired, unknown or already collected one
is a 410 `device_login_expired`. Polling faster than `interval` is a
429 `slow_down`.

Request body (`application/json`, required): [PollDeviceLoginRequest](#schema-polldeviceloginrequest)

Responses:

- `200`: Approved. The token is shown only in this response. [DeviceLoginToken](#schema-devicelogintoken)
- `202`: Not approved yet; poll again after `interval` seconds. [DeviceLoginPending](#schema-deviceloginpending)
- `403`: The person denied the request. [Error](#schema-error)
- `410`: The request expired, doesn't exist or was already collected. [Error](#schema-error)
- `400`: The request is malformed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getdevicelogin"></a>

### Show a CLI login awaiting approval

`GET /v1/device-logins/{user_code}`

- Operation: `getDeviceLogin`

For the approval page: the request under this code, if it's still
awaiting approval. Needs a signed-in web session; API keys and CLI
tokens get a 401.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `user_code` | path | string | yes | The code `mailgoose login` printed, such as `BCDF-GHJK`. Case, spaces and the dash don't matter. |

Responses:

- `200`: The request. [DeviceLogin](#schema-devicelogin)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-approvedevicelogin"></a>

### Approve a CLI login

`POST /v1/device-logins/{user_code}/approve`

- Operation: `approveDeviceLogin`

Lets the CLI that started this request sign in as the signed-in
person, with a full-scope token. Needs a signed-in web session.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `user_code` | path | string | yes | The code `mailgoose login` printed, such as `BCDF-GHJK`. Case, spaces and the dash don't matter. |

Responses:

- `204`: Approved; the CLI collects its token on its next poll.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-denydevicelogin"></a>

### Deny a CLI login

`POST /v1/device-logins/{user_code}/deny`

- Operation: `denyDeviceLogin`

The CLI that started this request stops waiting and signs nothing in. Needs a signed-in web session.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `user_code` | path | string | yes | The code `mailgoose login` printed, such as `BCDF-GHJK`. Case, spaces and the dash don't matter. |

Responses:

- `204`: Denied.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-revokecurrentclitoken"></a>

### Sign out the CLI

`DELETE /v1/cli-tokens/current`

- Operation: `revokeCurrentCliToken`
- CLI: `mailgoose logout`

Revokes the CLI token this request is made with, for `mailgoose
logout`. Only CLI tokens (`mg_cli_…`); revoke API keys with
`revokeApiKey`.

Responses:

- `204`: Revoked.
- `400`: The request wasn't made with a CLI token (code `not_a_cli_token`). [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getwhoami"></a>

### Who is calling

`GET /v1/whoami`

- Operation: `getWhoami`
- CLI: `mailgoose whoami`

The account, the person and the kind of credential behind this request.

Responses:

- `200`: The caller. [Whoami](#schema-whoami)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createsignup"></a>

### Sign up

`POST /v1/signup`

- Operation: `createSignup`
- CLI: `mailgoose signup`

Creates a pending account on the free plan and emails a six-digit code
to the address; using the code with `createSession` activates the
account. The answer is the same whether or not the address already
has an account: an address with an active account gets a sign-in code
instead, and no new account is made. A repeat within a minute sends no
new email.

Request body (`application/json`, required): [SignupRequest](#schema-signuprequest)

Responses:

- `202`: A code is on its way, if the address can receive one. [CodeSent](#schema-codesent)
- `400`: The request is malformed. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createsignin"></a>

### Email a sign-in code

`POST /v1/sign-in`

- Operation: `createSignIn`

Emails a six-digit code to an address with an account; use it with
`createSession`. The answer is the same whether or not the address has
an account, and an address with no account gets no email. An account
that hasn't finished signing up gets its sign-up code instead. A repeat
within a minute sends no new email. Code requests (here and in
`createSignup`) are limited to 5 an hour per address and 20 an hour
per IP.

Request body (`application/json`, required): [SignInRequest](#schema-signinrequest)

Responses:

- `202`: A code is on its way, if the address has an account. [CodeSent](#schema-codesent)
- `400`: The request is malformed. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createclitoken"></a>

### Get a CLI token with an emailed code

`POST /v1/cli-tokens`

- Operation: `createCliToken`
- CLI: `mailgoose signup`

Uses a code from `createSignup` or `createSignIn`, like
`createSession`, but answers with a full-scope CLI token instead of
setting a session cookie. This is how `mailgoose signup` finishes
without a browser: a person still has to read the code from the email
and type it in. On success a pending account becomes active. A wrong,
expired, used, replaced or locked code gets the same `invalid_code`
error (each new code request replaces the address's earlier unused
code); a code stops working after 5 wrong tries. After 10 wrong codes
for one address within an hour, across `createSession` and this,
even the right code gets 429 `too_many_wrong_codes` with
`Retry-After`. A suspended account gets `account_suspended` (403): it
has no CLI logins.

Request body (`application/json`, required): [CliTokenRequest](#schema-clitokenrequest)

Responses:

- `201`: Signed in; the token is shown only here. [DeviceLoginToken](#schema-devicelogintoken)
- `400`: The request is malformed. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createsession"></a>

### Start a web session with an emailed code

`POST /v1/sessions`

- Operation: `createSession`

Uses a code from `createSignup` or `createSignIn`. On success a
pending account becomes active, and the response sets an HttpOnly
session cookie that lasts 30 days. A wrong, expired, used, replaced
or locked code gets the same `invalid_code` error (each new code
request replaces the address's earlier unused code); a code stops
working after 5 wrong tries. After 10 wrong codes for one address
within an hour, across all its codes and whether or not it has an
account, even the right code gets 429 `too_many_wrong_codes` with
`Retry-After` until the hour passes.

Request body (`application/json`, required): [SessionRequest](#schema-sessionrequest)

Responses:

- `201`: Signed in. [Session](#schema-session)
- `400`: The request is malformed. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deleteallsessions"></a>

### Sign out everywhere

`DELETE /v1/sessions`

- Operation: `deleteAllSessions`

Ends every web session of the signed-in person, this one included, and
clears the session cookie.

Responses:

- `204`: Signed out everywhere.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getcurrentsession"></a>

### Who is signed in

`GET /v1/sessions/current`

- Operation: `getCurrentSession`

The account and person behind the session cookie.

Responses:

- `200`: The current session. [Session](#schema-session)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletecurrentsession"></a>

### Sign out

`DELETE /v1/sessions/current`

- Operation: `deleteCurrentSession`

Ends this session and clears the session cookie.

Responses:

- `204`: Signed out.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-account"></a>

## Account

<a id="op-getaccount"></a>

### Show account settings

`GET /v1/account`

- Operation: `getAccount`
- CLI: `mailgoose account get`

The account's name, plan, default From name and address, postal
address and time zone. `missing_for_send` lists the settings a
campaign can't launch without, `send_limit` its daily send limit now
and why it's lower than usual, and `terms` the version of the terms
the account accepted against the current one.

Responses:

- `200`: The account. [AccountSettings](#schema-accountsettings)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateaccount"></a>

### Change account settings

`PATCH /v1/account`

- Operation: `updateAccount`
- CLI: `mailgoose account update`

Changes only the fields sent. Send `null` to remove the default From
name, From address or postal address; the name and time zone can't be
removed. The postal address goes in the footer of every email, as
anti-spam law requires, and campaigns can't launch without it. The
From address is checked for format here; a campaign can only send
from a domain verified for the account.

Request body (`application/json`, required): [UpdateAccountRequest](#schema-updateaccountrequest)

Responses:

- `200`: The account after the change. [AccountSettings](#schema-accountsettings)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deleteaccount"></a>

### Delete the account

`DELETE /v1/account`

- Operation: `deleteAccount`
- CLI: `mailgoose account delete`
- Needs a `full`-scope key

Deletes the account and everything in it, now: contacts, emails,
sending domains (and their Amazon SES identities), API keys, CLI
logins and web sessions, and the person's sign-in. Only the billing
records the law requires stay, under a closed account with its name
and settings cleared. A paid plan's subscription is cancelled first,
at once, with no refund for the rest of the period; if Stripe can't
be reached the account isn't deleted (502), so try again. The
address can sign up again afterwards. `confirm` must be the
account's name exactly, as `getAccount` shows it. This can't be
undone.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `confirm` | query | string |  | The account's name, exactly. Required; a request without it is a 400. (It's checked after the key's scope, so a draft key always gets a 403.) |

Responses:

- `204`: Deleted. A web session's cookie is cleared.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `payment_provider_error`: Stripe couldn't make the Checkout page; try again shortly. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-acceptterms"></a>

### Accept the current terms

`POST /v1/account/terms`

- Operation: `acceptTerms`
- CLI: `mailgoose account accept-terms`
- Needs a `full`-scope key

Accepts the current version of mailgoose's terms of service,
anti-spam policy, privacy policy and data processing agreement for
the account. `version` must be the current version, as
`getAccount` shows it in `terms.current_version`; anything else is a
422 `terms_version_not_current`, so a person only accepts the version
they read. When the terms change, campaigns can't launch until the
new version is accepted (`new_terms_not_accepted`). Each acceptance
is kept, with its time and whether it came from the web app, the CLI
or an API key. Accepting the version already accepted changes
nothing.

Request body (`application/json`, required): [AcceptTermsRequest](#schema-accepttermsrequest)

Responses:

- `200`: The account, with the terms it has now accepted. [AccountSettings](#schema-accountsettings)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-api-keys"></a>

## API keys

<a id="op-listapikeys"></a>

### List API keys

`GET /v1/api-keys`

- Operation: `listApiKeys`
- CLI: `mailgoose keys list`
- Needs a `full`-scope key

The account's active API keys, oldest first. Secrets are never shown again.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of keys. [ApiKeyList](#schema-apikeylist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createapikey"></a>

### Create an API key

`POST /v1/api-keys`

- Operation: `createApiKey`
- CLI: `mailgoose keys create`
- Needs a `full`-scope key

Makes a key and answers with its secret, which is shown only this
once; store it somewhere safe. Keys made in production start
`mg_live_`, and keys made anywhere else start `mg_test_`. A `draft` key
can do everything except launch campaigns, change billing and manage
keys. An account can have 50 active keys.

Request body (`application/json`, required): [CreateApiKeyRequest](#schema-createapikeyrequest)

Responses:

- `201`: The new key, with its secret. [CreatedApiKey](#schema-createdapikey)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-revokeapikey"></a>

### Revoke an API key

`DELETE /v1/api-keys/{key_id}`

- Operation: `revokeApiKey`
- CLI: `mailgoose keys revoke`
- Needs a `full`-scope key

The key stops working on its next request. This can't be undone.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `key_id` | path | string (uuid) | yes | The key's `id`. |

Responses:

- `204`: Revoked.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-plan"></a>

## Plan and billing

<a id="op-getplan"></a>

### Show the account's plan

`GET /v1/plan`

- Operation: `getPlan`
- CLI: `mailgoose plan`

The account's plan (BIL-4): free, or paid by a Stripe subscription
at $5 a month or $50 a year for each plan unit. One unit covers the
first 2,500 counted contacts (subscribed and unconfirmed), and each
further 10,000, or part of one, is another. `units_needed` is what
the contacts make now; the subscription moves to it at its next
renewal.

It also gives the plan's terms from the server's own settings, so a
client words prices and allowances from them rather than its own
copies (MG-126): the contacts a unit covers, the free plan's limits,
the daily sending limits, and the cheapest credit pack.

Responses:

- `200`: The plan. [Plan](#schema-plan)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createplancheckout"></a>

### Start the paid plan

`POST /v1/plan/checkout`

- Operation: `createPlanCheckout`
- CLI: `mailgoose plan upgrade`
- Needs a `full`-scope key

Makes a Stripe Checkout page that starts the paid plan's card
subscription, billed monthly ($5 a unit) or yearly ($50 a unit), and
returns its URL; the person pays there, in a browser. Once Stripe
confirms it, the account is paid: up to its plan units' contacts, no
more free monthly credits, and credit packs to buy (BIL-5). Sales
tax is worked out at checkout. The page expires after 24 hours. An
account already on the paid plan gets a 409 `already_subscribed`;
createPlanPortal changes or cancels it.

Request body (`application/json`, required): [PlanCheckoutRequest](#schema-plancheckoutrequest)

Responses:

- `201`: The Checkout page to pay at. [PlanCheckout](#schema-plancheckout)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `409`: `plan_required`: credit packs are for the paid plan; start it with createPlanCheckout. `already_subscribed`: the account is already on the paid plan. `not_subscribed`: the account has no subscription to manage. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `payment_provider_error`: Stripe couldn't make the Checkout page; try again shortly. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createplanportal"></a>

### Manage the paid plan

`POST /v1/plan/portal`

- Operation: `createPlanPortal`
- CLI: `mailgoose plan manage`
- Needs a `full`-scope key

Makes a Stripe customer portal page for the account's subscription
and returns its URL: change the card, see invoices, or cancel. A
cancelled plan runs to the end of the period it's paid for, then the
account is free again; bought credits stay. An account that never
subscribed gets a 409 `not_subscribed`.

Responses:

- `201`: The portal page. [PlanPortal](#schema-planportal)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `409`: `plan_required`: credit packs are for the paid plan; start it with createPlanCheckout. `already_subscribed`: the account is already on the paid plan. `not_subscribed`: the account has no subscription to manage. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `payment_provider_error`: Stripe couldn't make the Checkout page; try again shortly. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-credits"></a>

## Credits

<a id="op-getcredits"></a>

### Show the credit balance

`GET /v1/credits`

- Operation: `getCredits`
- CLI: `mailgoose credits`

The account's balance, its plan, and when its next free grant comes.
One credit sends one email to one recipient. Every account, on the
free plan or the paid one, gets the free monthly credits when it
activates and on each monthly anniversary of that, and unused free credits expire when the next grant arrives.

Responses:

- `200`: The balance. [CreditSummary](#schema-creditsummary)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createcreditcheckout"></a>

### Start buying a credit pack

`POST /v1/credits/checkout`

- Operation: `createCreditCheckout`
- CLI: `mailgoose credits buy`
- Needs a `full`-scope key

Makes a Stripe Checkout page for a credit pack and returns its URL;
the person pays there, in a browser (BIL-3, BIL-6). Nothing is
charged until they do. Once Stripe says the payment went through,
the pack's credits are added, lasting 24 months. Packs are for the
paid plan (createPlanCheckout); a free account gets a 409
`plan_required`. Sales tax is worked out at checkout and Stripe
emails the receipt. The page expires after 24 hours. Packs: `10k`
($20), `50k` ($75), `200k` ($240) and `1m` ($900), unless the
server's configured otherwise.

Request body (`application/json`, required): [CreditCheckoutRequest](#schema-creditcheckoutrequest)

Responses:

- `201`: The Checkout page to pay at. [CreditCheckout](#schema-creditcheckout)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `409`: `plan_required`: credit packs are for the paid plan; start it with createPlanCheckout. `already_subscribed`: the account is already on the paid plan. `not_subscribed`: the account has no subscription to manage. [Error](#schema-error)
- `422`: `unknown_pack`: there's no pack by that name; `details.packs` lists the packs with their credits and prices. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `payment_provider_error`: Stripe couldn't make the Checkout page; try again shortly. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listcredittransactions"></a>

### List credit transactions

`GET /v1/credits/transactions`

- Operation: `listCreditTransactions`
- CLI: `mailgoose credits history`

Every change to the balance, newest first: grants, purchases,
reservations for a send and their release, spends, fees and expiries.
Amounts are signed, so the balance is their sum.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of transactions. [CreditTransactionList](#schema-credittransactionlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-domains"></a>

## Sending domains

<a id="op-listdomains"></a>

### List sending domains

`GET /v1/domains`

- Operation: `listDomains`
- CLI: `mailgoose domain delete`, `mailgoose domain get`, `mailgoose domain list`, `mailgoose domain verify`

The account's sending domains, oldest first, each with its DNS records and the result of its last check.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `name` | query | string |  | Only the domain with this name, such as `example.com`. |

Responses:

- `200`: A page of domains. [DomainList](#schema-domainlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createdomain"></a>

### Add a sending domain

`POST /v1/domains`

- Operation: `createDomain`
- CLI: `mailgoose domain add`

Sets the domain up in Amazon SES, with DKIM signing and a MAIL FROM
subdomain (`bounce.<domain>`), and answers with the DNS records to
add: three DKIM CNAMEs, the MAIL FROM MX and SPF TXT, and a suggested
DMARC TXT when the domain has no DMARC policy. Campaigns can only be
sent from a verified domain. The domain is checked every 5 minutes for
72 hours; `verifyDomain` checks it at once.

Request body (`application/json`, required): [CreateDomainRequest](#schema-createdomainrequest)

Responses:

- `201`: The new domain, with the records to add. [Domain](#schema-domain)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `domain_exists`: this account already has the domain. `domain_taken`: another mailgoose account has it. `domain_unavailable`: the domain is already set up in Amazon SES outside mailgoose's reach. Contact support for either of the last two. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getdomain"></a>

### Show a sending domain

`GET /v1/domains/{domain_id}`

- Operation: `getDomain`
- CLI: `mailgoose domain get`

The domain, its DNS records and the result of its last check.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `domain_id` | path | string (uuid) | yes | The domain's `id`. |

Responses:

- `200`: The domain. [Domain](#schema-domain)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletedomain"></a>

### Remove a sending domain

`DELETE /v1/domains/{domain_id}`

- Operation: `deleteDomain`
- CLI: `mailgoose domain delete`

Removes the domain and its Amazon SES identity. Mail can no longer be
sent from it. The DNS records can then be deleted.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `domain_id` | path | string (uuid) | yes | The domain's `id`. |

Responses:

- `204`: Removed.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-verifydomain"></a>

### Check a sending domain now

`POST /v1/domains/{domain_id}/verify`

- Operation: `verifyDomain`
- CLI: `mailgoose domain verify`

Looks up each DNS record and reports it as `found`, `missing` or
`wrong`, and asks Amazon SES whether it has verified the domain. The
domain is verified when every required record is found and SES
agrees. Checking a failed domain starts another 72 hours of background
checks; if SES had given up on its DKIM records, the domain is set up
again with new ones, and `records_changed` is true.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `domain_id` | path | string (uuid) | yes | The domain's `id`. |

Responses:

- `200`: The domain, as just checked. [Domain](#schema-domain)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-contacts"></a>

## Contacts

<a id="op-listcontacts"></a>

### List contacts

`GET /v1/contacts`

- Operation: `listContacts`
- CLI: `mailgoose contacts delete`, `mailgoose contacts export-data`, `mailgoose contacts get`, `mailgoose contacts list`, `mailgoose contacts update`, `mailgoose email preview`, `mailgoose tags add`, `mailgoose tags remove`

The account's contacts, newest first. Filters combine, every one must
match, and empty ones are ignored. The engagement filters (MG-113) are
what contacts did with past campaigns, from the same events as the
campaign reports, kept 12 months; only campaigns sent with tracking
on count. A filter naming a campaign that isn't the account's answers
422 `unknown_campaign`, one sent with tracking off 422
`tracking_off`, and one whose events are archived 410
`report_archived`. `GET /v1/contacts/count` counts the matches.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `email` | query | string |  | Only contacts whose address contains this, ignoring case. |
| `name` | query | string |  | Only contacts whose first, last or full name contains this, ignoring case. |
| `status` | query | array of [ContactStatus](#schema-contactstatus) |  | Only contacts with this status. Repeat it for more statuses; a contact with any one of them matches, as a segment's `statuses` do. |
| `tag_id` | query | array of string (uuid) |  | Only contacts with this tag. Repeat it for more tags; the contact must have every one, as a segment's `tag_ids` must. |
| `opened` | query | array of string (uuid) |  | Only contacts who opened this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_opened` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't open it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `clicked` | query | array of string (uuid) |  | Only contacts who clicked a link in this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_clicked` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't click it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `never_opened` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and opened none. A contact who got no such campaign isn't one. |
| `never_clicked` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and clicked none. |
| `opened_within_days` | query | integer |  | Only contacts who opened any campaign in the last this many days. |
| `clicked_within_days` | query | integer |  | Only contacts who clicked any campaign in the last this many days. |

Responses:

- `200`: A page of contacts. [ContactList](#schema-contactlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `410`: `report_archived`: the campaign launched more than 12 months ago, and its raw events were deleted; only the report's saved numbers are left. [Error](#schema-error)
- `422`: An engagement filter names a campaign it can't use: `unknown_campaign` (not one of the account's campaigns) or `tracking_off` (sent with open and click tracking off, so it has no opens or clicks). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createcontact"></a>

### Add a contact

`POST /v1/contacts`

- Operation: `createContact`
- CLI: `mailgoose contacts add`

Adds one contact. The address is stored in lower case and must be new
to the account. An address that was deleted after it unsubscribed,
bounced or complained comes back with that status, whatever
`status` asks for, so it isn't mailed again by mistake. A free
account, or a tester account (MG-86) on any plan, holds at most 500
counted contacts (unconfirmed and subscribed); one more gets 402
`contact_limit`.

Request body (`application/json`, required): [CreateContactRequest](#schema-createcontactrequest)

Responses:

- `201`: The new contact. [Contact](#schema-contact)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `402`: `contact_limit`: a free account, or a tester account (MG-86) on any plan, holds at most 1,000 counted contacts (unconfirmed and subscribed), and a tester account 500. `details.limit` is the limit and `details.count` the counted contacts now. A free account's signup forms take up to 100 more before they answer with it. Other paid accounts have no cap. [Error](#schema-error)
- `409`: `contact_exists`: the account already has a contact with that address. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-countcontacts"></a>

### Count contacts

`GET /v1/contacts/count`

- Operation: `countContacts`
- CLI: `mailgoose contacts count`

How many of the account's contacts match the same filters as listing them; with none, every contact.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email` | query | string |  | Only contacts whose address contains this, ignoring case. |
| `name` | query | string |  | Only contacts whose first, last or full name contains this, ignoring case. |
| `status` | query | array of [ContactStatus](#schema-contactstatus) |  | Only contacts with this status. Repeat it for more statuses; a contact with any one of them matches, as a segment's `statuses` do. |
| `tag_id` | query | array of string (uuid) |  | Only contacts with this tag. Repeat it for more tags; the contact must have every one, as a segment's `tag_ids` must. |
| `opened` | query | array of string (uuid) |  | Only contacts who opened this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_opened` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't open it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `clicked` | query | array of string (uuid) |  | Only contacts who clicked a link in this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_clicked` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't click it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `never_opened` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and opened none. A contact who got no such campaign isn't one. |
| `never_clicked` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and clicked none. |
| `opened_within_days` | query | integer |  | Only contacts who opened any campaign in the last this many days. |
| `clicked_within_days` | query | integer |  | Only contacts who clicked any campaign in the last this many days. |

Responses:

- `200`: The number of matching contacts. [ContactCount](#schema-contactcount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `410`: `report_archived`: the campaign launched more than 12 months ago, and its raw events were deleted; only the report's saved numbers are left. [Error](#schema-error)
- `422`: An engagement filter names a campaign it can't use: `unknown_campaign` (not one of the account's campaigns) or `tracking_off` (sent with open and click tracking off, so it has no opens or clicks). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-exportcontacts"></a>

### Export contacts as CSV

`GET /v1/contacts/export`

- Operation: `exportContacts`
- CLI: `mailgoose export`

The account's contacts as a CSV file, oldest first, with the same
filters as listing them; with none, every contact. Columns: `email`,
`first_name`, `last_name`, `status`, `tags` (names separated by
commas), `source`, `created_at`, `status_changed_at`,
`permission_confirmed` (true or false for contacts an import added,
whether the account confirmed it had their permission; empty for
others), then `signup_form_id`, `signup_at`, `signup_ip` and
`signup_confirmed_at` (the contact's latest signup through a form;
empty for none), then one column for each contact field
(`listContactFields`), in that order, headed by the field's name.
Importing the file back gives the same contacts and tags. A
cell that starts with `=`, `+`, `-` or `@` gets a `'` in front so a
spreadsheet doesn't run it as a formula; imports take it off again.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email` | query | string |  | Only contacts whose address contains this, ignoring case. |
| `name` | query | string |  | Only contacts whose first, last or full name contains this, ignoring case. |
| `status` | query | array of [ContactStatus](#schema-contactstatus) |  | Only contacts with this status. Repeat it for more statuses; a contact with any one of them matches, as a segment's `statuses` do. |
| `tag_id` | query | array of string (uuid) |  | Only contacts with this tag. Repeat it for more tags; the contact must have every one, as a segment's `tag_ids` must. |
| `opened` | query | array of string (uuid) |  | Only contacts who opened this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_opened` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't open it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `clicked` | query | array of string (uuid) |  | Only contacts who clicked a link in this campaign. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `not_clicked` | query | array of string (uuid) |  | Only contacts who were delivered this campaign and didn't click it. Repeat it for more campaigns; each must match. At most 20 campaigns across the engagement filters. |
| `never_opened` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and opened none. A contact who got no such campaign isn't one. |
| `never_clicked` | query | boolean |  | With `true`, only contacts who were delivered at least one campaign sent with tracking on, in the last 12 months of events, and clicked none. |
| `opened_within_days` | query | integer |  | Only contacts who opened any campaign in the last this many days. |
| `clicked_within_days` | query | integer |  | Only contacts who clicked any campaign in the last this many days. |

Responses:

- `200`: The contacts, as CSV with a header row.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `410`: `report_archived`: the campaign launched more than 12 months ago, and its raw events were deleted; only the report's saved numbers are left. [Error](#schema-error)
- `422`: An engagement filter names a campaign it can't use: `unknown_campaign` (not one of the account's campaigns) or `tracking_off` (sent with open and click tracking off, so it has no opens or clicks). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getcontact"></a>

### Show a contact

`GET /v1/contacts/{contact_id}`

- Operation: `getContact`
- CLI: `mailgoose contacts get`

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `contact_id` | path | string (uuid) | yes | The contact's `id`. |

Responses:

- `200`: The contact. [Contact](#schema-contact)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updatecontact"></a>

### Change a contact

`PATCH /v1/contacts/{contact_id}`

- Operation: `updateContact`
- CLI: `mailgoose contacts update`

Changes only the fields sent; `null` removes a first or last name.
`fields` changes only the keys it names. A
contact that unsubscribed, bounced or complained can't be subscribed
again here (422 `contact_suppressed`): the person subscribes again
through a signup form. Bounced and complained come only from Amazon
SES.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `contact_id` | path | string (uuid) | yes | The contact's `id`. |

Request body (`application/json`, required): [UpdateContactRequest](#schema-updatecontactrequest)

Responses:

- `200`: The contact as changed. [Contact](#schema-contact)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `contact_exists`: the account already has a contact with that address. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletecontact"></a>

### Delete a contact

`DELETE /v1/contacts/{contact_id}`

- Operation: `deleteContact`
- CLI: `mailgoose contacts delete`

Deletes the contact and everything about it. If it had unsubscribed,
bounced or complained, only a hash of its address stays, on the
account's suppression list, so adding the address again keeps that
status.

With `erase=true`, for a person's request to erase their data, the
address also goes from import skip reports, and a hash of it always
stays on the suppression list (as unsubscribed, unless it bounced or
complained), so it isn't added back and mailed from an old list.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `contact_id` | path | string (uuid) | yes | The contact's `id`. |
| `erase` | query | boolean |  | Erase every trace of the address, keeping only a hash on the suppression list. |

Responses:

- `204`: Deleted.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getcontactdata"></a>

### Everything stored about a contact

`GET /v1/contacts/{contact_id}/data`

- Operation: `getContactData`
- CLI: `mailgoose contacts export-data`

For a person's data request: the contact, when each tag was put on
it, the import that added it and whether the account confirmed
permission for it, and import rows with its address that weren't
added. Delete with `erase=true` removes all of it.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `contact_id` | path | string (uuid) | yes | The contact's `id`. |

Responses:

- `200`: The contact's data. [ContactData](#schema-contactdata)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-tags"></a>

## Tags

<a id="op-listtags"></a>

### List tags

`GET /v1/tags`

- Operation: `listTags`
- CLI: `mailgoose automation create`, `mailgoose automation step add`, `mailgoose automation step update`, `mailgoose automation trigger`, `mailgoose contacts count`, `mailgoose contacts list`, `mailgoose export`, `mailgoose segment create`, `mailgoose segment update`, `mailgoose tags add`, `mailgoose tags delete`, `mailgoose tags list`, `mailgoose tags remove`, `mailgoose tags rename`

The account's tags by name, each with how many contacts have it.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `name` | query | string |  | Only the tag with this name, ignoring case. |

Responses:

- `200`: A page of tags. [TagList](#schema-taglist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createtag"></a>

### Create a tag

`POST /v1/tags`

- Operation: `createTag`
- CLI: `mailgoose tags create`

Request body (`application/json`, required): [CreateTagRequest](#schema-createtagrequest)

Responses:

- `201`: The new tag. [Tag](#schema-tag)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `tag_exists`: the account already has a tag with that name, ignoring case. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-renametag"></a>

### Rename a tag

`PATCH /v1/tags/{tag_id}`

- Operation: `renameTag`
- CLI: `mailgoose tags rename`

Contacts keep the tag under its new name.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `tag_id` | path | string (uuid) | yes | The tag's `id`. |

Request body (`application/json`, required): [RenameTagRequest](#schema-renametagrequest)

Responses:

- `200`: The renamed tag. [Tag](#schema-tag)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `tag_exists`: the account already has a tag with that name, ignoring case. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletetag"></a>

### Delete a tag

`DELETE /v1/tags/{tag_id}`

- Operation: `deleteTag`
- CLI: `mailgoose tags delete`

Takes the tag off every contact and off the recipients of draft and
scheduled campaigns, then deletes it. The response counts both. A
signup form offering the tag in a `tag_choices` block stops offering
it; a block left with no tags is the form's `tag_choices_empty`
problem until it's changed.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `tag_id` | path | string (uuid) | yes | The tag's `id`. |

Responses:

- `200`: What deleting the tag changed. [TagDeleted](#schema-tagdeleted)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-tagcontacts"></a>

### Tag contacts

`POST /v1/tags/{tag_id}/contacts`

- Operation: `tagContacts`
- CLI: `mailgoose tags add`

Puts the tag on the contacts listed in `contact_ids` (up to 1,000), or
on every contact matching `filter`; an empty filter is every contact.
Ids that aren't this account's are skipped.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `tag_id` | path | string (uuid) | yes | The tag's `id`. |

Request body (`application/json`, required): [ContactSelection](#schema-contactselection)

Responses:

- `200`: How many contacts were selected and how many gained the tag. [TagChange](#schema-tagchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-untagcontacts"></a>

### Untag contacts

`POST /v1/tags/{tag_id}/contacts/remove`

- Operation: `untagContacts`
- CLI: `mailgoose tags remove`

Takes the tag off the selected contacts, chosen as in `tagContacts`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `tag_id` | path | string (uuid) | yes | The tag's `id`. |

Request body (`application/json`, required): [ContactSelection](#schema-contactselection)

Responses:

- `200`: How many contacts were selected and how many lost the tag. [TagChange](#schema-tagchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-previewtagchange"></a>

### Preview a bulk tag change

`POST /v1/tags/{tag_id}/contacts/preview`

- Operation: `previewTagChange`
- CLI: `mailgoose tags add`, `mailgoose tags remove`

Says what tagContacts (`change` `add`) or untagContacts (`remove`)
would do with the same selection, changing nothing (MG-147): how
many contacts are selected, how many would gain or lose the tag,
and each active automation whose trigger the change would set off,
with how many contacts would start a run in it. Those are the
changed contacts that are subscribed, have no run in it now, and
never went through it before or may go through it again. The web
app asks before a change that starts any; an agent can show the
same to the person first. The counts are as of now.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `tag_id` | path | string (uuid) | yes | The tag's `id`. |

Request body (`application/json`, required): [TagChangePreviewRequest](#schema-tagchangepreviewrequest)

Responses:

- `200`: What the change would do. [TagChangePreview](#schema-tagchangepreview)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-contact-fields"></a>

## Contact fields

<a id="op-listcontactfields"></a>

### List contact fields

`GET /v1/contact-fields`

- Operation: `listContactFields`
- CLI: `mailgoose automation step add`, `mailgoose automation step update`, `mailgoose fields delete`, `mailgoose fields list`, `mailgoose fields rename`

The account's own contact fields (MG-130), in the order they were
made, which is the order the contacts table and the contacts export
show them in. An account has at most `contact_field_limit` of them
(`getPlan`).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of fields. [ContactFieldList](#schema-contactfieldlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createcontactfield"></a>

### Create a contact field

`POST /v1/contact-fields`

- Operation: `createContactField`
- CLI: `mailgoose fields create`

Adds a text field to every contact. Its `key`, which contacts'
`fields` use, is worked out from the name: lower case, each run of
anything but `a`-`z` and `0`-`9` becomes `_`, with no `_` at either
end, and `f_` in front when it doesn't start with a letter
("Company size" is `company_size`, "2nd email" `f_2nd_email`). A name
whose key is one of a contact's own columns (`email`, `first_name`,
`last_name`, `status`, `tags`, `source`, `id`, `contact_id`,
`created_at`, `updated_at`, `status_changed_at`,
`permission_confirmed`, or an export column such as `signup_ip`) or
the `unsubscribe_url` merge tag is refused with 422
`reserved_field_name`. Each field is a merge tag by its key, such as
`{{company_size|a few}}`. An account on any plan has at
most 20 fields; one more is a 409 `field_limit`.

Request body (`application/json`, required): [CreateContactFieldRequest](#schema-createcontactfieldrequest)

Responses:

- `201`: The new field. [ContactField](#schema-contactfield)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `field_exists`: the account already has a field with that name, ignoring case, or one whose key the name works out to (`details.key`). `field_limit`: the account has as many fields as its plan allows; `details.limit` is the limit and `details.count` the fields now. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-renamecontactfield"></a>

### Rename a contact field

`PATCH /v1/contact-fields/{field_id}`

- Operation: `renameContactField`
- CLI: `mailgoose fields rename`

Changes the field's name, its label and export header. Its `key` and
every contact's value stay. The new name follows the same rules as a
new field's.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `field_id` | path | string (uuid) | yes | The contact field's `id`. |

Request body (`application/json`, required): [RenameContactFieldRequest](#schema-renamecontactfieldrequest)

Responses:

- `200`: The renamed field. [ContactField](#schema-contactfield)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `field_exists`: the account already has a field with that name, ignoring case, or one whose key the name works out to (`details.key`). `field_limit`: the account has as many fields as its plan allows; `details.limit` is the limit and `details.count` the fields now. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletecontactfield"></a>

### Delete a contact field

`DELETE /v1/contact-fields/{field_id}`

- Operation: `deleteContactField`
- CLI: `mailgoose fields delete`

Deletes the field and every contact's value for it, which can't be
undone. The response counts the contacts that had a value.

A field whose merge tag (`{{key}}`) is in the email of a draft or
scheduled campaign isn't deleted: the answer is 409 `field_in_use`,
naming those emails. Take the tag out of them, or give those
campaigns another email, first. An email no such campaign uses
doesn't stop the delete; its check then reports the tag as unknown.
Nor is a field deleted while a signup form has a `field` or
`hidden` block for it (the same 409, naming the forms): take those
blocks off the forms first.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `field_id` | path | string (uuid) | yes | The contact field's `id`. |

Responses:

- `200`: What deleting the field changed. [ContactFieldDeleted](#schema-contactfielddeleted)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `field_in_use`: the email of a draft or scheduled campaign uses the field's merge tag, or a signup form asks for the field or sets it. `details.key` is the field's key, `details.emails` lists those emails and `details.forms` those forms (`id` and `name` each). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-imports"></a>

## Imports and exports

<a id="op-listimports"></a>

### List CSV imports

`GET /v1/imports`

- Operation: `listImports`
- CLI: `mailgoose import list`

The account's imports, newest first.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of imports. [ImportList](#schema-importlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createimport"></a>

### Import contacts from a CSV file

`POST /v1/imports`

- Operation: `createImport`
- CLI: `mailgoose import`

Checks the file and queues it; the import runs in the background, so
poll `getImport` until `status` is `done` or `failed`. The first row
is the header. Columns for email, first name and last name are found
from common headers ("Email", "Email Address", "First Name",
"Surname" and so on), or named in `columns`. Commas, semicolons and
tabs all work as separators. `previewImport` shows how a file would
be read, with each column's first values, before it's imported.

Contacts pasted from a spreadsheet often have no header row. Send
`has_header: false` for those: every row is a contact, columns are
named by position (`#1`, `#2` ...), and the email column is the
first one whose first row holds an address, unless `columns` names
it. `previewImport`'s `has_header_guess` says which a file looks
like. Leave `file_name` out for pasted contacts.

Other columns can fill the account's contact fields
(`listContactFields`). A column whose header matches a field's name
or key, compared loosely, fills that field unless `field_columns`
says otherwise; `field_columns` names a field's column, or leaves
the field out with an empty string. `new_fields` makes a field from
a column, named after its header unless a name is given. New fields
are made when the import is created, all or none: past the plan's
field limit (`field_limit`), or with a name that's taken
(`field_exists`) or not allowed, nothing is made or queued. A blank
cell sets no value, and a value is cut to 500 characters on one
line.

Imported contacts are `unconfirmed` unless `permission_confirmed` says
the account has these people's permission to mail them; then they're
`subscribed`. Rows with a bad address, a repeat of an earlier row, an
address already in the account, a suppressed address, or one past a
free account's 1,000-contact limit are skipped and listed by
`listImportSkippedRows`. An existing contact isn't added again and
keeps its name, status and tags, but its contact fields take the
row's non-blank values; `existing_updated` counts the contacts that
changed.

Every import says where its people came from in `list_source`; an
import carries no proof that they asked for mail, the way a form
signup does. Each added contact's consent record (`getContactData`)
keeps the source and when it was given.

The file's addresses are checked as it's queued: `checks` counts rows
that aren't addresses, role addresses (info@, sales@ ...) and
addresses at disposable (throwaway) mail domains. An import is held
for review when role and disposable addresses are over 10% of its
valid rows, rows that aren't addresses are over 5% of all rows, or at
least half of its addresses (and at least 200) are already on lists
imported to other mailgoose accounts. So is an account's first import
of more than 2,000 rows, and an import that would take a free account
past its limit. A held import's contacts are added but not mailed
until mailgoose approves it; `hold_message` says why it's held.

The request body can be up to 10 MB.

Request body (`application/json`, required): [CreateImportRequest](#schema-createimportrequest)

Responses:

- `202`: The import, queued. [Import](#schema-import)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `413`: `request_too_large`: the request body is over the operation's limit. [Error](#schema-error)
- `422`: The file can't be imported, and nothing was queued. `code` says why: `no_rows`, `no_email_column` (name the column in `columns.email`), `invalid_mapping` (a named column isn't in the header), `invalid_encoding` (not UTF-8), `invalid_csv` (a quote never closes), `too_many_rows` (over 100,000), `file_too_large`, `tag_not_found`, `too_many_tags`, `list_source_required` (say where the list came from), `list_source_detail_required` (describe an `other` source), `invalid_list_source`, `unknown_field` (`field_columns` names a field the account doesn't have), `invalid_field_name` or `reserved_field_name` (a new field's name isn't allowed), `field_exists` (a new field's name or key is taken) or `field_limit` (the new fields would pass the plan's field limit). Nothing is made or queued. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-previewimport"></a>

### Preview how a CSV file would be imported

`POST /v1/imports/preview`

- Operation: `previewImport`
- CLI: `mailgoose import preview`

Reads a file the way `createImport` would with the same `columns`,
and changes nothing. It shows the separator, how many contact rows
there are, and each column with its first few values and the field it
would become, so the person can check the columns before importing.
It also guesses whether the first row is a header
(`has_header_guess`); send the same `has_header` to both calls.
Each column shows the contact field it would fill (`custom_field`),
including one matched by its header, or make (`new_field`), with the
same `field_columns` and `new_fields`.
A problem `createImport` would refuse the file for, such as no email
column or a named column that isn't there, is in `problem` instead of
an error, so the columns can still be shown. Only a file whose header
row can't be read (`no_rows` for an empty file, `invalid_encoding`,
`invalid_csv`) or that's over 10 MB (`file_too_large`) is an error.

The request body can be up to 10 MB.

Request body (`application/json`, required): [PreviewImportRequest](#schema-previewimportrequest)

Responses:

- `200`: How the file would be imported. [ImportPreview](#schema-importpreview)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `413`: `request_too_large`: the request body is over the operation's limit. [Error](#schema-error)
- `422`: The file can't be imported, and nothing was queued. `code` says why: `no_rows`, `no_email_column` (name the column in `columns.email`), `invalid_mapping` (a named column isn't in the header), `invalid_encoding` (not UTF-8), `invalid_csv` (a quote never closes), `too_many_rows` (over 100,000), `file_too_large`, `tag_not_found`, `too_many_tags`, `list_source_required` (say where the list came from), `list_source_detail_required` (describe an `other` source), `invalid_list_source`, `unknown_field` (`field_columns` names a field the account doesn't have), `invalid_field_name` or `reserved_field_name` (a new field's name isn't allowed), `field_exists` (a new field's name or key is taken) or `field_limit` (the new fields would pass the plan's field limit). Nothing is made or queued. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getimport"></a>

### Get an import

`GET /v1/imports/{import_id}`

- Operation: `getImport`
- CLI: `mailgoose import`, `mailgoose import status`

How far the import got, what it added and how many rows it skipped, by reason.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `import_id` | path | string (uuid) | yes | The import's `id`. |

Responses:

- `200`: The import. [Import](#schema-import)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-cancelimport"></a>

### Cancel a waiting import

`POST /v1/imports/{import_id}/cancel`

- Operation: `cancelImport`
- CLI: `mailgoose import cancel`

Cancels a Mailchimp import that is `waiting` for the paid plan. The
contacts it already took off the list (unsubscribed and bounced) stay
as they are; the rest never come in. Its `waiting_note` says when a
wait won't end by itself. Cancelling a cancelled import changes
nothing. Any other import can't be cancelled (409
`import_not_waiting`).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `import_id` | path | string (uuid) | yes | The import's `id`. |

Responses:

- `200`: Cancelled, now or before. [Import](#schema-import)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `import_not_waiting`: only an import that's waiting for the paid plan can be cancelled. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listimportskippedrows"></a>

### List an import's skipped rows

`GET /v1/imports/{import_id}/skipped-rows`

- Operation: `listImportSkippedRows`
- CLI: `mailgoose import`, `mailgoose import status`

Every row the import didn't add and why, in file order.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `import_id` | path | string (uuid) | yes | The import's `id`. |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of skipped rows. [SkippedRowList](#schema-skippedrowlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-exportimportskippedrows"></a>

### Download an import's skipped rows as CSV

`GET /v1/imports/{import_id}/skipped-rows/export`

- Operation: `exportImportSkippedRows`
- CLI: `mailgoose import skipped`

Every row the import didn't add, as a CSV file in file order, with a
header row. Columns: `row` (the line in the file, where the header is
1), `source` (for a Mailchimp import, the export file and row as
`file:row`; empty for a CSV), `email` (as written), `reason` (a
`SkipReason`) and `why` (the reason in a sentence). A cell that
starts with `=`, `+`, `-` or `@` gets a `'` in front so a
spreadsheet doesn't run it as a formula.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `import_id` | path | string (uuid) | yes | The import's `id`. |

Responses:

- `200`: The skipped rows, as CSV with a header row.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createmailchimpbundle"></a>

### Upload a Mailchimp export

`POST /v1/imports/mailchimp/bundles`

- Operation: `createMailchimpBundle`
- CLI: `mailgoose import mailchimp upload`

Reads a Mailchimp export and keeps it for 7 days, unconfirmed: the
account export ZIP (Account > Settings > Manage my data > Export
data), an audience export ZIP, or one audience CSV. Nothing is
imported yet. The response holds the preview: the audiences found,
what importing the contacts would do, and the HTML emails the
templates and the newest campaigns would become.
`confirmMailchimpBundle` starts the import.

Send the file as `multipart/form-data`, in the part `file`, at most
25 MB; a larger account exports one audience at a time. An account
keeps at most 3 unconfirmed uploads and sends one at a time. A CSV doesn't say which columns are Mailchimp groups, so name
them in `group_columns` (one part each) to bring them in as tags;
`audience_name` names the audience of an export that doesn't say
(default "Mailchimp"). The other columns are merge fields, which can
fill contact fields (`preview.contacts.merge_fields`), apart from
Mailchimp's own (member rating, location, notes and the like), which
aren't imported and are listed in `preview.contacts.dropped_fields`.

Request body (`multipart/form-data`, required): [CreateMailchimpBundleRequest](#schema-createmailchimpbundlerequest)

Responses:

- `201`: The upload, unconfirmed, with its preview. [MailchimpBundle](#schema-mailchimpbundle)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `too_many_uploads`: the account already has 3 unconfirmed uploads; confirm or delete one (`deleteMailchimpBundle`), or wait for one to expire. `upload_in_progress`: another upload for the account is still arriving. `upload_confirmed`: a confirmed upload can't be deleted. [Error](#schema-error)
- `413`: `request_too_large`: the request body is over the operation's limit. [Error](#schema-error)
- `422`: The export can't be read or imported, and nothing was kept or queued. `code` says why: `not_zip_or_csv`, `bad_zip`, `unsafe_path`, `too_large` (over 1 GB unpacked), `too_many_members` (over the import's limit), `too_many_columns`, `no_email_column`, `unknown_status`, `nothing_to_read`, `file_required`, `invalid_audience_name`, `invalid_group_column`, `too_many_group_columns`, `permission_required`, `too_many_tags`, `invalid_campaigns`, `invalid_idempotency_key`, `idempotency_key_reused`, `upload_used` (the file was already imported and removed), or for `field_columns` and `new_fields` `invalid_mapping`, `unknown_field`, `field_exists`, `field_limit`, `invalid_field_name` or `reserved_field_name`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getmailchimpbundle"></a>

### Get an uploaded Mailchimp export

`GET /v1/imports/mailchimp/bundles/{bundle_id}`

- Operation: `getMailchimpBundle`
- CLI: `mailgoose import mailchimp confirm`, `mailgoose import mailchimp preview`

The upload with its preview as it was worked out on upload, except
what the merge fields would become (`preview.contacts.merge_fields`
and `preview.contacts.fields`), which is worked out again against
the account's contact fields as they are now. Once confirmed, it
says how far its emails have got, and `preview` is null.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `bundle_id` | path | string (uuid) | yes | The uploaded export's `id`, from `createMailchimpBundle`. |

Responses:

- `200`: The upload. [MailchimpBundle](#schema-mailchimpbundle)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletemailchimpbundle"></a>

### Delete an unconfirmed Mailchimp export

`DELETE /v1/imports/mailchimp/bundles/{bundle_id}`

- Operation: `deleteMailchimpBundle`
- CLI: `mailgoose import mailchimp delete`

Deletes an upload that hasn't been confirmed, with its file, freeing
one of the account's 3 unconfirmed uploads. A confirmed upload stays
with its import.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `bundle_id` | path | string (uuid) | yes | The uploaded export's `id`, from `createMailchimpBundle`. |

Responses:

- `204`: Deleted.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `too_many_uploads`: the account already has 3 unconfirmed uploads; confirm or delete one (`deleteMailchimpBundle`), or wait for one to expire. `upload_in_progress`: another upload for the account is still arriving. `upload_confirmed`: a confirmed upload can't be deleted. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-confirmmailchimpbundle"></a>

### Import an uploaded Mailchimp export

`POST /v1/imports/mailchimp/bundles/{bundle_id}/confirm`

- Operation: `confirmMailchimpBundle`
- CLI: `mailgoose import mailchimp confirm`

Starts the import: the contacts as a Mailchimp import (follow it with
`getImport` and `import_id`), and the HTML emails, which this upload
reports in `emails`. Both run in the background.

`permission_confirmed` must be true: it says these people agreed to
get your email. Mailchimp's subscribed contacts come in subscribed,
with no confirmation email; pending ones come in unconfirmed,
unsubscribed ones unsubscribed and cleaned ones bounced. `campaigns`
is how many of the newest campaigns become emails (default 10, at
most 100); every template does.

Each audience also gets a signup form in its name, listed in
`forms`, to replace its Mailchimp embedded form: email, first name
and last name, double opt-in on, and the `audience: <name>` tag
when there's more than one audience, plus the `form_tags` picked
from its groups. These forms are drafts and take no signups until
they're saved. Running the import again makes no second form for an
audience. `form_tags` that aren't groups of the export's audiences
are refused with 422 `unknown_form_tag`.

Merge fields beyond first and last name can fill contact fields, as
a CSV import's columns do, a merge field named as the preview's
`merge_fields[].name` standing for a column: `field_columns` names
the merge field each existing contact field comes from (a field left
out takes a merge field whose name matches its name or key), and
`new_fields` the fields to make. Without `new_fields`, a field is
made for each merge field not matched, in Mailchimp's order, while
the plan's field limit has room, and the rest are left out, as the
preview shows; `new_fields: []` makes none. New fields are made when
the import is created, all or none: past the limit the import is
refused with 422 `field_limit` and nothing is made or queued. A
contact already here takes the non-blank values, as in a CSV import.

Confirming again returns the upload as it is. `idempotency_key`
(default: the hash of the contacts) makes a second upload of the same
export return the import already made.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `bundle_id` | path | string (uuid) | yes | The uploaded export's `id`, from `createMailchimpBundle`. |

Request body (`application/json`, required): [ConfirmMailchimpBundleRequest](#schema-confirmmailchimpbundlerequest)

Responses:

- `202`: The upload, confirmed; its import and emails are queued. [MailchimpBundle](#schema-mailchimpbundle)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: The export can't be read or imported, and nothing was kept or queued. `code` says why: `not_zip_or_csv`, `bad_zip`, `unsafe_path`, `too_large` (over 1 GB unpacked), `too_many_members` (over the import's limit), `too_many_columns`, `no_email_column`, `unknown_status`, `nothing_to_read`, `file_required`, `invalid_audience_name`, `invalid_group_column`, `too_many_group_columns`, `permission_required`, `too_many_tags`, `invalid_campaigns`, `invalid_idempotency_key`, `idempotency_key_reused`, `upload_used` (the file was already imported and removed), or for `field_columns` and `new_fields` `invalid_mapping`, `unknown_field`, `field_exists`, `field_limit`, `invalid_field_name` or `reserved_field_name`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-connectmailchimp"></a>

### Start connecting a Mailchimp account

`POST /v1/imports/mailchimp/connect`

- Operation: `connectMailchimp`
- CLI: `mailgoose import mailchimp connect`

Returns a link to Mailchimp's page where the person lets mailgoose
read their Mailchimp account. Open it in a browser signed in to this
mailgoose account: Mailchimp sends the browser back to mailgoose,
which connects the account only when that browser's session is this
account's. The link works once, for 10 minutes; a new one replaces it.

Mailchimp's access doesn't expire and isn't limited, so mailgoose
keeps it for at most 24 hours, only reads with it, and forgets it
once the import is done or on `disconnectMailchimp`.

Answers 503 `mailchimp_not_configured` where connecting isn't set up;
uploading Mailchimp's export (`createMailchimpBundle`) still works.

Responses:

- `200`: The link to open. [MailchimpConnect](#schema-mailchimpconnect)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getmailchimpconnection"></a>

### Get the connected Mailchimp account

`GET /v1/imports/mailchimp/connection`

- Operation: `getMailchimpConnection`
- CLI: `mailgoose import mailchimp connection`

Whether a Mailchimp account is connected, which one, and when
mailgoose forgets it. The access itself is never returned.

Responses:

- `200`: The connection, or `connected: false`. [MailchimpConnection](#schema-mailchimpconnection)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-disconnectmailchimp"></a>

### Forget the connected Mailchimp account

`POST /v1/imports/mailchimp/disconnect`

- Operation: `disconnectMailchimp`
- CLI: `mailgoose import mailchimp disconnect`

Deletes mailgoose's access to the connected Mailchimp account now,
and any unused connect link. Answers `connected: false` even when
nothing was connected. To remove mailgoose from the Mailchimp account
as well, do that in Mailchimp's own settings.

Responses:

- `200`: Nothing is connected now. [MailchimpConnection](#schema-mailchimpconnection)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listmailchimpaudiences"></a>

### List the connected Mailchimp account's audiences

`GET /v1/imports/mailchimp/audiences`

- Operation: `listMailchimpAudiences`
- CLI: `mailgoose import mailchimp audiences`

The audiences of the Mailchimp account connected with
`connectMailchimp`, by name, with Mailchimp's own counts and whether
each asks for double opt-in. Pick their ids for
`createMailchimpFetch`.

Answers 409 `mailchimp_not_connected` when no account is connected,
and 409 `mailchimp_access_revoked` (and forgets the connection) when
Mailchimp no longer takes mailgoose's access.

Responses:

- `200`: The audiences. [MailchimpAudienceList](#schema-mailchimpaudiencelist)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `409`: `mailchimp_not_connected`: no Mailchimp account is connected, or the connection has expired; connect one with `connectMailchimp`. `mailchimp_access_revoked`: Mailchimp no longer takes mailgoose's access, so the connection was forgotten; connect again. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `mailchimp_unavailable`: Mailchimp's API didn't answer, or refused the request. Try again in a few minutes. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createmailchimpfetch"></a>

### Fetch audiences and emails from the connected Mailchimp account

`POST /v1/imports/mailchimp/fetch`

- Operation: `createMailchimpFetch`
- CLI: `mailgoose import mailchimp fetch`

Starts reading the connected Mailchimp account: every member of the
chosen audiences, whatever their status, with their merge fields,
groups, tags, opt-in and signup times and IPs and GDPR permissions;
each chosen saved segment as a tag `segment: <name>` on its members
as they are now (a snapshot that doesn't update); and the content of
the newest sent campaigns. It runs in the background: poll
`getMailchimpFetch` until `status` is `done`, when `bundle` is the
result, previewed and confirmed like an uploaded export
(`confirmMailchimpBundle`). Confirming it forgets the connection.

Mailchimp's API doesn't give a template's HTML, so templates come
over only by uploading the account export.

An account runs one fetch at a time (409 `fetch_in_progress`), and a
finished one counts toward the 3 unconfirmed bundles an account
keeps.

Request body (`application/json`, required): [CreateMailchimpFetchRequest](#schema-createmailchimpfetchrequest)

Responses:

- `202`: The fetch, queued. [MailchimpFetch](#schema-mailchimpfetch)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `mailchimp_not_connected` or `mailchimp_access_revoked`, as for `listMailchimpAudiences`. `fetch_in_progress`: the account's earlier fetch hasn't finished. `too_many_uploads`: the account already has 3 unconfirmed bundles; confirm or delete one. [Error](#schema-error)
- `422`: The request is well formed but a field is wrong. `code` says which problem, such as `invalid_email`, `invalid_account_name`, `account_name_not_allowed`, `terms_not_accepted` or `invalid_code`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getmailchimpfetch"></a>

### Get a fetch from Mailchimp

`GET /v1/imports/mailchimp/fetch/{fetch_id}`

- Operation: `getMailchimpFetch`
- CLI: `mailgoose import mailchimp fetch`, `mailgoose import mailchimp fetch-status`

How a fetch is going: the step, the audience being read and the
members read so far. Once `done`, `bundle` is the fetched bundle
with its preview; once `failed`, `error` says why. Finished fetches
are kept for 7 days.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `fetch_id` | path | string (uuid) | yes | The fetch's `id`, from `createMailchimpFetch`. |

Responses:

- `200`: The fetch. [MailchimpFetch](#schema-mailchimpfetch)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-images"></a>

## Images

<a id="op-listimages"></a>

### List uploaded images

`GET /v1/images`

- Operation: `listImages`
- CLI: `mailgoose image list`

The account's uploaded images, newest first.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of images. [ImageList](#schema-imagelist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-uploadimage"></a>

### Upload an image

`POST /v1/images`

- Operation: `uploadImage`
- CLI: `mailgoose image upload`

Stores a picture for image blocks and answers with its `url`, which
goes in an image block's `src`. JPEG, PNG, GIF and WebP up to 5 MB
are accepted, checked by what the file holds, not its name, and an
account keeps up to 1,000. The file
is sent base64-encoded in `data`, so the request body can be up to
7 MB. `mailgoose image upload ./pic.png` does the encoding.

Request body (`application/json`, required): [UploadImageRequest](#schema-uploadimagerequest)

Responses:

- `201`: The stored image. [Image](#schema-image)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `413`: `request_too_large`: the request body is over the operation's limit. [Error](#schema-error)
- `422`: `invalid_image`: the file is empty, over 5 MB, or isn't a JPEG, PNG, GIF or WebP; `details.detected` says what it looks like when it's another kind of file. `too_many_images`: the account already keeps 1,000 images. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-emails"></a>

## Emails

<a id="op-listemails"></a>

### List emails

`GET /v1/emails`

- Operation: `listEmails`
- CLI: `mailgoose email list`

The account's emails, newest first, without their content.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of emails. [EmailList](#schema-emaillist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createemail"></a>

### Create an email

`POST /v1/emails`

- Operation: `createEmail`
- CLI: `mailgoose email create`

Makes an email of kind `blocks` (the default) or `html`. Without a
`document`, a blocks email starts with only its footer and an html
email with empty HTML; both get default settings. The kind can't
change later.

Request body (`application/json`, required): [CreateEmailRequest](#schema-createemailrequest)

Responses:

- `201`: The new email. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `422`: `invalid_document`: the document breaks the schema; `message` names the place, such as `blocks[2].href`, and `details.path` holds it. `invalid_name` (empty or over 200 characters), `invalid_kind` (not blocks or html) or `kind_mismatch` (a document of the other kind). `invalid_html`: an html document's markup has errors, listed in `details.issues` as importEmailHtml describes; empty markup is allowed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getemail"></a>

### Get an email

`GET /v1/emails/{email_id}`

- Operation: `getEmail`
- CLI: `mailgoose email blocks add`, `mailgoose email blocks move`, `mailgoose email blocks remove`, `mailgoose email blocks update`, `mailgoose email get`, `mailgoose email import-html`, `mailgoose email replace`, `mailgoose email update`

The email with its whole document, and the automations that send it.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Responses:

- `200`: The email. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateemail"></a>

### Rename an email or change its settings

`PATCH /v1/emails/{email_id}`

- Operation: `updateEmail`
- CLI: `mailgoose email update`

Changes the name, some settings, or both. Settings left out keep their
values. `version` must be the email's current version; if someone
saved it since, nothing changes and the answer is a 409
`version_conflict`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Request body (`application/json`, required): [UpdateEmailRequest](#schema-updateemailrequest)

Responses:

- `200`: The email as saved, with its new version. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_document`: the document breaks the schema; `message` names the place, such as `blocks[2].href`, and `details.path` holds it. `invalid_name` (empty or over 200 characters), `invalid_kind` (not blocks or html) or `kind_mismatch` (a document of the other kind). `invalid_html`: an html document's markup has errors, listed in `details.issues` as importEmailHtml describes; empty markup is allowed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deleteemail"></a>

### Delete an email

`DELETE /v1/emails/{email_id}`

- Operation: `deleteEmail`
- CLI: `mailgoose email delete`

Deletes the email, which can't be undone. An email that the draft or
live version of an automation sends is a 409 `email_in_use`, naming
those automations; getEmail lists them under `automations`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Responses:

- `204`: Deleted.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `email_in_use`: the draft or live version of an automation sends the email; `details.automations` lists them (`id` and `name`). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-replaceemaildocument"></a>

### Replace an email's whole document

`PUT /v1/emails/{email_id}/document`

- Operation: `replaceEmailDocument`
- CLI: `mailgoose email replace`

Swaps the settings and content for the `document` given, checked
whole. A document read with getEmail and sent back unchanged saves
unchanged. Blocks keep the ids they bring; a block without an `id`
gets a new one, and a blocks document without a footer gets one at
the end. `version` works as in updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Request body (`application/json`, required): [ReplaceEmailDocumentRequest](#schema-replaceemaildocumentrequest)

Responses:

- `200`: The email as saved, with its new version. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_document`: the document breaks the schema; `message` names the place, such as `blocks[2].href`, and `details.path` holds it. `invalid_name` (empty or over 200 characters), `invalid_kind` (not blocks or html) or `kind_mismatch` (a document of the other kind). `invalid_html`: an html document's markup has errors, listed in `details.issues` as importEmailHtml describes; empty markup is allowed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-importemailhtml"></a>

### Replace an html email's markup

`PUT /v1/emails/{email_id}/html`

- Operation: `importEmailHtml`
- CLI: `mailgoose email import-html`

Swaps an html email's markup for `html`, whole, after checking it.
Errors stop the import and nothing changes: malformed markup,
script elements, forms, frames, embedded objects, external
stylesheets, inline event handlers, `javascript:` addresses, no
`{{unsubscribe_url}}`, or more than 102 KB. CSS that major clients
drop is only a warning; the import goes ahead and returns them.
Every problem has the line it's on. Settings stay as they are.
When sent, an email that doesn't show the account's postal address
gets it in a footer at the bottom. `version` works as in
updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Request body (`application/json`, required): [ImportEmailHtmlRequest](#schema-importemailhtmlrequest)

Responses:

- `200`: The email as saved, with its new version, and any warnings. [ImportEmailHtmlResult](#schema-importemailhtmlresult)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_html`: the markup has errors and nothing changed. `details.issues` lists each, with its `line`, `code` and `message`; `message` names the first. `kind_mismatch`: the email is a blocks email, which has no markup. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-previewemail"></a>

### Preview an email as it will look

`GET /v1/emails/{email_id}/preview`

- Operation: `previewEmail`
- CLI: `mailgoose email preview`

Renders the email as it will be sent, filled in with sample data:
first name Alex, last name Rivera, email alex@example.com, no value
for any contact field (so each field's tag shows its fallback, or
nothing), and an unsubscribe link that goes nowhere. With
`contact_id`, it's filled in from that contact instead: its name,
address and contact field values. `desktop` returns the email
itself; `mobile` returns a page that shows it in a 375 pixel frame,
so its narrow-screen rules apply. A free account's preview, like its
test sends and every copy it sends, ends with a small "Sent by
mailgoose" line under the footer, linking to the sign-up page; it
can't be edited or removed, and the paid plan's copies don't carry
it. Until the account has a postal
address, the footer shows a placeholder where it goes. The page
runs no scripts.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |
| `width` | query | string: one of `desktop`, `mobile` |  | desktop (the default) or mobile. |
| `contact_id` | query | string (uuid) |  | A contact of the account to fill the merge tags from, in place of the sample person. 404 when the account has no such contact. |

Responses:

- `200`: The rendered email, as HTML.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `invalid_merge_tags`: a merge tag can't be filled or a link is unsafe; `details.problems` lists each with its `path` (such as `blocks[2].text`, or `html`) and `message`. `empty_email`: an html email with no markup yet. `invalid_html`: the html email's markup fails the import check (possible only for markup saved before a check was added); `details.problems` lists each with its `line`, `code` and `message`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-checkemail"></a>

### Check an email before sending it

`POST /v1/emails/{email_id}/check`

- Operation: `checkEmail`
- CLI: `mailgoose email check`

Looks the email over and answers what would stop it going
(`errors`) and what some readers would trip on (`warnings`). Errors
block a launch; warnings don't. The answer is 200 either way; `ok`
is false when there are errors.

Error codes: `missing_subject`, `missing_from` (no From on the email
or the account, where no default applies: with shared sending on
and no verified domain on the account, a missing From is the
owner's sign-in address, and the check warns `shared_domain`
instead (MG-108)), `unverified_from` (the From isn't on a verified
sending domain, nor, with shared sending on, a verified sender
address), `unverified_reply_to` (the email would go from the shared
sending domain, and its Reply-To isn't a verified sender or on a
verified domain), `missing_postal_address`, `empty_email`,
`merge_tag` (a tag that can't be filled: neither a built-in tag nor
one of the account's contact field keys, which the message lists),
`missing_unsubscribe`,
`broken_link` (not a full web address, or the page or site doesn't
exist), `too_large` (over 102 KB as rendered), `invalid_html`, and
`unsafe_link` (on Google Web Risk's malware, phishing or unwanted
software lists; `url` names it).

Warning codes: `insecure_link` (http://), `link_unreachable` (an
error status or a timeout), `link_not_checked` (a private address,
a port other than 80 or 443, the check ran out of time, or links were
checked too often), `link_safety_not_checked` (links weren't looked
up on the phishing and malware lists: the lookup isn't set up, or
didn't answer within 2 seconds; they pass), `missing_alt`,
`near_size_limit` (over 90 KB), `unsupported_css`,
`merge_tag_no_fallback` (a contact field's tag, such as
`{{company}}`, with no fallback, so contacts with no value for the
field get nothing there; `{{company|your team}}` has one), and
`shared_domain` (the email goes from mailgoose's shared sending
domain because its From isn't on a verified domain; adding the
domain is better for deliverability and trust).

Each link is fetched once with a HEAD request (GET if the site
refuses HEAD), 3 seconds per link and 10 seconds in all, up to 50
links. Links to private, loopback or link-local addresses, or to ports
other than 80 and 443, aren't fetched, whichever way they get there.
One account's checks fetch links at most 10 times a minute; later
checks still run, with their links reported as not checked.

Every web link is also looked up on Google Web Risk's lists, by
where it goes (one of mailgoose's own tracked links by its
target). Answers are cached, so a campaign's links are looked up
once. A listed link also stops a test send, and stops a launch and
pauses the account's sending.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Responses:

- `200`: What the check found. [EmailCheck](#schema-emailcheck)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-duplicateemail"></a>

### Duplicate an email

`POST /v1/emails/{email_id}/duplicate`

- Operation: `duplicateEmail`
- CLI: `mailgoose email duplicate`

Copies the email's settings and content into a new email, named
"Copy of" the original unless a `name` is given. Block ids stay the
same in the copy.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Request body (`application/json`, optional): [DuplicateEmailRequest](#schema-duplicateemailrequest)

Responses:

- `201`: The new copy. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `invalid_document`: the document breaks the schema; `message` names the place, such as `blocks[2].href`, and `details.path` holds it. `invalid_name` (empty or over 200 characters), `invalid_kind` (not blocks or html) or `kind_mismatch` (a document of the other kind). `invalid_html`: an html document's markup has errors, listed in `details.issues` as importEmailHtml describes; empty markup is allowed. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listemailblocks"></a>

### List an email's blocks

`GET /v1/emails/{email_id}/blocks`

- Operation: `listEmailBlocks`
- CLI: `mailgoose email blocks list`

Every block of a blocks email in document order, a columns block's
contents right after it, each with where it is. `version` is the
email's version, to name in the next change.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Responses:

- `200`: The blocks. [EmailBlockList](#schema-emailblocklist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `kind_mismatch`: the email is html, which has no blocks. `invalid_document`: the block or the fields break the schema, or the change would (such as columns inside a column); `details.path` names the place. `footer_locked`: the change would remove or move the footer, add a second one, or put a block after it. `invalid_position`: the place can't be used, such as `after` a block that isn't there or `column` without `parent_id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-addemailblock"></a>

### Add a block

`POST /v1/emails/{email_id}/blocks`

- Operation: `addEmailBlock`
- CLI: `mailgoose email blocks add`

Adds one block to a blocks email. Where it goes: `after` a block's id
(in that block's list), or `index` in the top level, or in column
`column` (0 is the first, leftmost) of the columns block `parent_id`. With no
position the block goes last, which at the top level is just before
the footer. The block is checked as in a whole document; leave out
its `id` to get a new one. `version` works as in updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |

Request body (`application/json`, required): [AddEmailBlockRequest](#schema-addemailblockrequest)

Responses:

- `201`: The block as saved, and the email with its new version. [EmailBlockChange](#schema-emailblockchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `kind_mismatch`: the email is html, which has no blocks. `invalid_document`: the block or the fields break the schema, or the change would (such as columns inside a column); `details.path` names the place. `footer_locked`: the change would remove or move the footer, add a second one, or put a block after it. `invalid_position`: the place can't be used, such as `after` a block that isn't there or `column` without `parent_id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateemailblock"></a>

### Change a block's fields

`PATCH /v1/emails/{email_id}/blocks/{block_id}`

- Operation: `updateEmailBlock`
- CLI: `mailgoose email blocks update`

Sets the `fields` given on one block, wherever it is. Fields left out
keep their values. The block's `id` and `type` can't change.
`version` works as in updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |
| `block_id` | path | [BlockId](#schema-blockid) | yes | The block's `id`. |

Request body (`application/json`, required): [UpdateEmailBlockRequest](#schema-updateemailblockrequest)

Responses:

- `200`: The block as saved, and the email with its new version. [EmailBlockChange](#schema-emailblockchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such email in this account. `block_not_found`: the email has no block with that id. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `kind_mismatch`: the email is html, which has no blocks. `invalid_document`: the block or the fields break the schema, or the change would (such as columns inside a column); `details.path` names the place. `footer_locked`: the change would remove or move the footer, add a second one, or put a block after it. `invalid_position`: the place can't be used, such as `after` a block that isn't there or `column` without `parent_id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-removeemailblock"></a>

### Remove a block

`DELETE /v1/emails/{email_id}/blocks/{block_id}`

- Operation: `removeEmailBlock`
- CLI: `mailgoose email blocks remove`

Removes one block, and a columns block's contents with it. The footer
can't be removed. `version` is the email's version when you read it,
as in updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |
| `block_id` | path | [BlockId](#schema-blockid) | yes | The block's `id`. |
| `version` | query | integer | yes | The email's version when you read it. |

Responses:

- `200`: The email as saved, with its new version. [Email](#schema-email)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such email in this account. `block_not_found`: the email has no block with that id. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `kind_mismatch`: the email is html, which has no blocks. `invalid_document`: the block or the fields break the schema, or the change would (such as columns inside a column); `details.path` names the place. `footer_locked`: the change would remove or move the footer, add a second one, or put a block after it. `invalid_position`: the place can't be used, such as `after` a block that isn't there or `column` without `parent_id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-moveemailblock"></a>

### Move a block

`POST /v1/emails/{email_id}/blocks/{block_id}/move`

- Operation: `moveEmailBlock`
- CLI: `mailgoose email blocks move`

Moves one block, and a columns block's contents with it, to a new
place, given as in addEmailBlock. `index` is the place the block
ends up at. The footer can't move, and nothing can go after it.
`version` works as in updateEmail.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `email_id` | path | string (uuid) | yes | The email's `id`. |
| `block_id` | path | [BlockId](#schema-blockid) | yes | The block's `id`. |

Request body (`application/json`, required): [MoveEmailBlockRequest](#schema-moveemailblockrequest)

Responses:

- `200`: The block as saved, and the email with its new version. [EmailBlockChange](#schema-emailblockchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such email in this account. `block_not_found`: the email has no block with that id. [Error](#schema-error)
- `409`: `version_conflict`: the email was saved since the version given was read, and nothing changed. `details.current_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `kind_mismatch`: the email is html, which has no blocks. `invalid_document`: the block or the fields break the schema, or the change would (such as columns inside a column); `details.path` names the place. `footer_locked`: the change would remove or move the footer, add a second one, or put a block after it. `invalid_position`: the place can't be used, such as `after` a block that isn't there or `column` without `parent_id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-campaigns"></a>

## Campaigns

<a id="op-listcampaigns"></a>

### List campaigns

`GET /v1/campaigns`

- Operation: `listCampaigns`
- CLI: `mailgoose campaign list`

The account's campaigns, newest first. List items leave out
`recipient_count`, and each has a `summary` of its report's numbers:
null for a campaign that hasn't been launched.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `status` | query | [CampaignStatus](#schema-campaignstatus) |  | Only campaigns in this status. |

Responses:

- `200`: A page of campaigns. [CampaignList](#schema-campaignlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createcampaign"></a>

### Create a campaign

`POST /v1/campaigns`

- Operation: `createCampaign`
- CLI: `mailgoose campaign create`

Makes a draft campaign: an email, who it goes to and when. Nothing is
sent until it's launched. `recipients` is `{"all": true}` for every
subscribed contact, or `{"tag_ids": [...]}` for the subscribed
contacts with any of the tags. Leave `send_at` out (or null) to send
when launched.

Request body (`application/json`, required): [CreateCampaignRequest](#schema-createcampaignrequest)

Responses:

- `201`: The new campaign. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `422`: `invalid_campaign`: a part breaks a rule; `details.field` names it (`name`, `email_id`, `recipients` or `send_at`). `unknown_email`, `unknown_tag` and `unknown_segment`: an id isn't one of the account's. `segment_invalid` (counting recipients only): the segment has a condition it can't use now; `details.problems` lists them. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-countcampaignrecipients"></a>

### Count recipients

`POST /v1/campaigns/recipient-count`

- Operation: `countCampaignRecipients`
- CLI: `mailgoose campaign count`

Counts who a choice of recipients would reach now: subscribed
contacts only, the same way a campaign picks them. Changes nothing.

Request body (`application/json`, required): [RecipientCountRequest](#schema-recipientcountrequest)

Responses:

- `200`: The count. [RecipientCount](#schema-recipientcount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `422`: `invalid_campaign`: a part breaks a rule; `details.field` names it (`name`, `email_id`, `recipients` or `send_at`). `unknown_email`, `unknown_tag` and `unknown_segment`: an id isn't one of the account's. `segment_invalid` (counting recipients only): the segment has a condition it can't use now; `details.problems` lists them. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getcampaign"></a>

### Get a campaign

`GET /v1/campaigns/{campaign_id}`

- Operation: `getCampaign`
- CLI: `mailgoose campaign get`

The campaign, with `recipient_count` counted now.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Responses:

- `200`: The campaign. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updatecampaign"></a>

### Change a campaign

`PATCH /v1/campaigns/{campaign_id}`

- Operation: `updateCampaign`
- CLI: `mailgoose campaign update`

Changes the parts given; the rest stay. Only drafts can be changed:
a launched campaign was confirmed as it is. `send_at: null` sends
when launched. With `version`, the change is
refused if the campaign changed since that version was read.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Request body (`application/json`, required): [UpdateCampaignRequest](#schema-updatecampaignrequest)

Responses:

- `200`: The changed campaign. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `422`: `invalid_campaign`: a part breaks a rule; `details.field` names it (`name`, `email_id`, `recipients` or `send_at`). `unknown_email`, `unknown_tag` and `unknown_segment`: an id isn't one of the account's. `segment_invalid` (counting recipients only): the segment has a condition it can't use now; `details.problems` lists them. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletecampaign"></a>

### Delete a draft campaign

`DELETE /v1/campaigns/{campaign_id}`

- Operation: `deleteCampaign`
- CLI: `mailgoose campaign delete`

Deletes a draft. Campaigns past draft stay, for their record.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Responses:

- `204`: Deleted.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-testcampaign"></a>

### Send a test of a campaign

`POST /v1/campaigns/{campaign_id}/test`

- Operation: `testCampaign`
- CLI: `mailgoose campaign test`

Sends the campaign's email, rendered as recipients will get it, to
the account owner, or to up to 5 addresses (`to`) that are the
owner's or on one of the account's verified sending domains. Each
subject starts `[Test] `, and the unsubscribe link and header point
at a page that only says it's a test. Tests use no credits; an
account can send 50 test emails in any 24 hours. The campaign
records the test in `last_test`, which launch checks. Drafts only.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Request body (`application/json`, optional): [TestCampaignRequest](#schema-testcampaignrequest)

Responses:

- `200`: Sent. [TestSendResult](#schema-testsendresult)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `422`: `not_ready`: something stops the email being sent; `details.problems` lists each with its `code` (`no_email`, `missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `missing_subject`, `empty_email`, `merge_tag`, `invalid_html`, `unsafe_link` with the link in `url`), `message` and `hint`. `unverified_from` also has `from_email`, the From, and `shared_sending`, true when shared sending is on: the owner's own sign-in address then sends as it is, and so does a sender address added with `addSenderAddress` once its link is opened. `invalid_test`: `to` has an address that isn't one, or more than 5. `test_recipient_not_allowed`: an address in `to` isn't the owner's or on a verified sending domain; `details.address` names it. `test_recipient_suppressed`: an address in `to` unsubscribed, bounced or complained (the owner's own address is never refused); `details.address` names it. `test_mode`: the account is in test mode (MG-80) and an address in `to` is neither the owner's nor a confirmed test address, whatever its domain; `details.address` names it. `tester_limit`: a tester account (MG-86) has ended, or the test needs more tester credits than are left (simulator addresses need none); `details` has `needed`, `credits`, `used`, `left`, `until` and `ended`. A tester account may also test to SES mailbox simulator addresses (`*@simulator.amazonses.com`). [Error](#schema-error)
- `429`: `test_limit`: the account has sent 50 test emails in the last 24 hours; Retry-After says when enough have aged out. `rate_limited`: the API's request limit. [Error](#schema-error)
- `502`: `test_send_failed`: a copy was refused, by the send guard or the mail provider, or the provider didn't answer. Copies before it went; copies after it weren't tried. `details.address` is the copy's address, and `details.counted` is true when it still counts toward the day's tests because it may have gone (no answer); a refused copy, and the copies after it, don't count. For an automation's test, `details.step_id` names the step whose copy it was. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-launchcampaign"></a>

### Launch a campaign, after confirmation

`POST /v1/campaigns/{campaign_id}/launch`

- Operation: `launchCampaign`
- CLI: `mailgoose campaign launch`
- Needs a `full`-scope key

Launching takes two calls (CAM-3, CAM-4).

1. Without `confirm`, nothing is launched. If the campaign can go
   out, the answer is a 409 `confirmation_required` whose
   `details.summary` has the subject, From, recipient count, send
   time and credit cost, and `details.code` a one-time code. If it
   can't, a 422 `not_ready` lists every reason.
2. Show the summary to the person. Only after they say yes, call
   again with `confirm` set to the code. That launches it: in one
   transaction the compiled email is copied into the campaign, its
   recipients are fixed, one credit each is reserved, and the send
   is queued. A campaign with a send time becomes `scheduled`;
   otherwise `sending`.

A code lasts 15 minutes, works once, allows 5 wrong tries, and
stops working if the campaign or its email changes; ask for a new
summary then. Launching a campaign that's already launched, or a
retry with the same `Idempotency-Key`, changes nothing and returns
the same result. A draft-scope key gets a 403.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Request body (`application/json`, optional): [LaunchCampaignRequest](#schema-launchcampaignrequest)

Responses:

- `200`: Launched, now or by an earlier call. [LaunchResult](#schema-launchresult)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `confirmation_required`: nothing was launched. `details.summary` (`campaign_id`, `name`, `subject`, `from`, `reply_to`, `shared_domain`, `sender`, `default_from`, `recipient_count`, `send_at`, `credits`, `balance`, `warnings`) is what the person confirms. `shared_domain` is true when the campaign goes from mailgoose's shared sending domain (MG-85) because its From isn't on a verified domain: `from` is then the account's shared address, and `sender` the verified address it was set to go from (null otherwise). `default_from` is true when neither the email nor the account sets a From, so it goes as the owner's sign-in address (`sender`) by default (MG-108), with replies to it. Show it, with a nudge to add the sender's domain; `details.code` the code that launches it once they say yes, and `details.expires_at` when the code stops working. `campaign_locked`: the campaign isn't a draft and wasn't launched; `details.status` is its status. [Error](#schema-error)
- `422`: `not_ready`: the campaign can't launch; `details.problems` lists each reason with its `code`, `message` and `hint`: Prepare's (`no_email`, `missing_from`, `unverified_from` (with `from_email` and `shared_sending`, as for a test), `unverified_reply_to` (on the shared sending domain, the Reply-To must be a verified sender or on a verified domain), `missing_postal_address`, `missing_subject`, `empty_email`, `merge_tag`), `check_failed` (an email check error), `unsafe_link` (a link on Google Web Risk's malware, phishing or unwanted software lists, named in `url`; it also pauses the account's sending), `untested` (no test since the last change), `send_at_passed`, `account_paused`, `account_suspended`, `account_in_review` (a new account waiting for its sign-up review; not for an account in test mode), `signup_rejected` (the account's sign-up review was rejected and its suspension lifted without approving it; not for an account in test mode), `test_mode` (the account is in test mode and the campaign reaches anyone but its confirmed test addresses and its owner; `details.recipients` and `details.not_test_addresses`), `new_terms_not_accepted` (the terms changed and the account hasn't accepted the new version; `details.current_version` and `details.accepted_version`, then `acceptTerms`), `subscription_past_due` (sending is paused until the paid plan's payment goes through; listed after `account_paused` when another pause took over the past-due one, which then stays after the payment until it's lifted), `no_recipients`, `credits_short` with `details.needed`, `details.balance` and `details.short`, and `tester_limit` (a tester account, MG-86, that has ended, or whose campaign needs more tester credits than are left; `details.needed`, `details.credits`, `details.used`, `details.left`, `details.until` and `details.ended`), `over_contact_limit` (a free account holds more than 1,000 counted contacts, which its signup forms can cause by up to 100; `details.count` and `details.limit`; upgrade or remove contacts), and `segment_invalid` (the campaign's segment has a condition it can't use now, such as a deleted tag; `details.segment_id` and `details.problems`, each with `condition`, `id` and `code`). `invalid_confirmation`: the code can't be used; `details.reason` is `no_code`, `expired`, `wrong`, `too_many_attempts`, `changed`, or `audience_grew` (the campaign now reaches more than a tenth more contacts than the summary counted, with `details.summarized_count` and `details.recipient_count`). Ask for a new summary. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-cancelcampaign"></a>

### Cancel a scheduled campaign, or a waiting slice's rest

`POST /v1/campaigns/{campaign_id}/cancel`

- Operation: `cancelCampaign`
- CLI: `mailgoose campaign cancel`
- Needs a `full`-scope key

Stops a scheduled campaign before its send time (CAM-6). Nobody gets
it, and the credits reserved at launch come back. A campaign whose
first slice is out and whose rest is waiting (`slice.state`
`slice_hold` or `held`) can be cancelled the same way: the rest
never goes and its credits come back. Cancelling a cancelled
campaign changes nothing. Once it is sending it can't be cancelled
(409 `campaign_locked`).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Responses:

- `200`: Cancelled, now or before. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getcampaignreport"></a>

### Get a campaign's report

`GET /v1/campaigns/{campaign_id}/report`

- Operation: `getCampaignReport`
- CLI: `mailgoose campaign report`

What happened to a campaign (REP-1, REP-2): copies sent, delivered,
hard bounced, complaints, unsubscribes, unique opens, unique and
total clicks, credits used, and clicks per link. Opens come from a
tracking image that some mail apps load without anyone reading, so
they can run high; clicks are exact. It's counted from the stored events when asked, so it's as
fresh as they are (deliveries, bounces and complaints arrive from
SES within a minute or two). A draft's numbers are all 0. Raw events
are kept 12 months after launch; after that the report is the one
saved then, with `archived` true.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Responses:

- `200`: The report. [CampaignReport](#schema-campaignreport)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listcampaignreportrecipients"></a>

### List who opened, clicked, bounced or unsubscribed

`GET /v1/campaigns/{campaign_id}/report/recipients`

- Operation: `listCampaignReportRecipients`
- CLI: `mailgoose campaign report`

A campaign's recipients by what they did (REP-1, REP-3), in the
order they were queued, each with the contact's id, email and name
and when it first happened. `activity` picks the list: `opened`,
`clicked` (with `link` to narrow it to one link, by its position in
the report), `bounced` (hard bounces), `complained`,
`unsubscribed`, or `not_opened` and `not_clicked`: recipients whose
copy was delivered and who haven't opened or clicked. A contact
deleted since the send is left out, so a list can be shorter than
the report's count. Opens and clicks of a campaign sent with
tracking off are a 422 `tracking_off`. Raw events are kept 12
months after launch; after that this is a 410 `report_archived`,
and only the report's saved numbers are left. A draft has none.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |
| `activity` | query | [ReportActivity](#schema-reportactivity) | yes | Which recipients to list. |
| `link` | query | integer |  | With `activity=clicked`, only those who clicked the link at this position in the report's `links`, from 1. |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of recipients. [ReportRecipientList](#schema-reportrecipientlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `410`: `report_archived`: the campaign launched more than 12 months ago, and its raw events were deleted; only the report's saved numbers are left. [Error](#schema-error)
- `422`: `tracking_off`: the campaign was sent with open and click tracking off, so there are no opens or clicks to list. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-exportcampaignreportrecipients"></a>

### Export who opened, clicked, bounced or unsubscribed as CSV

`GET /v1/campaigns/{campaign_id}/report/recipients/export`

- Operation: `exportCampaignReportRecipients`
- CLI: `mailgoose campaign report`

The whole of a recipient list (see listing them) as a CSV file.
Columns: `email`, `first_name`, `last_name`, `contact_id`, then when
it happened: `first_opened_at`, `first_clicked_at`, `bounced_at`,
`complained_at` or `unsubscribed_at` (none for `not_opened` and
`not_clicked`). A cell that starts with `=`, `+`, `-` or `@` gets a
`'` in front so a spreadsheet doesn't run it as a formula.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |
| `activity` | query | [ReportActivity](#schema-reportactivity) | yes | Which recipients to list. |
| `link` | query | integer |  | With `activity=clicked`, only those who clicked the link at this position in the report's `links`, from 1. |

Responses:

- `200`: The recipients, as CSV with a header row.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `410`: `report_archived`: the campaign launched more than 12 months ago, and its raw events were deleted; only the report's saved numbers are left. [Error](#schema-error)
- `422`: `tracking_off`: the campaign was sent with open and click tracking off, so there are no opens or clicks to list. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-reschedulecampaign"></a>

### Move a scheduled campaign's send time

`POST /v1/campaigns/{campaign_id}/reschedule`

- Operation: `rescheduleCampaign`
- CLI: `mailgoose campaign reschedule`
- Needs a `full`-scope key

Moves a scheduled campaign to a new send time (CAM-6), in the future
and at most a year ahead. Nothing else about it changes. Once it has
started sending it can't be moved (409 `campaign_locked`).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Request body (`application/json`, required): [RescheduleCampaignRequest](#schema-reschedulecampaignrequest)

Responses:

- `200`: Moved. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `422`: `invalid_campaign`: a part breaks a rule; `details.field` names it (`name`, `email_id`, `recipients` or `send_at`). `unknown_email`, `unknown_tag` and `unknown_segment`: an id isn't one of the account's. `segment_invalid` (counting recipients only): the segment has a condition it can't use now; `details.problems` lists them. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-automations"></a>

## Automations

<a id="op-listautomations"></a>

### List automations

`GET /v1/automations`

- Operation: `listAutomations`
- CLI: `mailgoose automation activate`, `mailgoose automation delete`, `mailgoose automation discard-changes`, `mailgoose automation export`, `mailgoose automation get`, `mailgoose automation import`, `mailgoose automation list`, `mailgoose automation pause`, `mailgoose automation publish`, `mailgoose automation rename`, `mailgoose automation report`, `mailgoose automation resume`, `mailgoose automation runs`, `mailgoose automation runs remove`, `mailgoose automation step add`, `mailgoose automation step move`, `mailgoose automation step remove`, `mailgoose automation step update`, `mailgoose automation test`, `mailgoose automation trigger`, `mailgoose automation update`

The account's automations by name, each with its draft, its live
version (null until it's first turned on), the draft's
`problems` and a `summary` of its runs. An account has at most `automation_limit` of them
(`getPlan`), in any state.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `name` | query | string |  | Only the automation with this name, ignoring case. |

Responses:

- `200`: A page of automations. [AutomationList](#schema-automationlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createautomation"></a>

### Create an automation

`POST /v1/automations`

- Operation: `createAutomation`
- CLI: `mailgoose automation create`

Makes a draft automation with a name, optionally its trigger and
reentry setting, and no steps yet. Nothing runs until it's turned
on. A draft may be incomplete: a missing trigger, or a tag trigger
with no tag yet, shows in `problems`. The trigger's tag or form must
be one of the account's (422 `unknown_tag`, `unknown_form`); a
malformed trigger is a 422 `invalid_definition` naming the place in
`details.path`. An account has at most 20 automations, in any
state; one more is a 409 `automation_limit`.

Request body (`application/json`, required): [CreateAutomationRequest](#schema-createautomationrequest)

Responses:

- `201`: The new automation. [Automation](#schema-automation)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `automation_exists`: the account already has an automation with that name, ignoring case. `automation_limit`: the account has as many automations as its plan allows; `details.limit` is the limit and `details.count` the automations now. [Error](#schema-error)
- `422`: The automation can't be saved: `invalid_automation_name`, `invalid_definition` (the document or trigger is malformed; `message` names the place, such as `trigger.tag_id`, and `details.path` holds it), or a trigger naming a tag or form that isn't one of the account's: `unknown_tag` or `unknown_form`, with `details.field` and `details.id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getautomation"></a>

### Get an automation

`GET /v1/automations/{automation_id}`

- Operation: `getAutomation`
- CLI: `mailgoose automation get`, `mailgoose automation import`, `mailgoose automation report`, `mailgoose automation step add`, `mailgoose automation step move`, `mailgoose automation step remove`, `mailgoose automation step update`

The automation's draft, its live version (null until it's first
turned on) and the draft's `problems`: each gap to fill before it
can be turned on, on its step (`step_id`, null for the trigger).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `200`: The automation. [Automation](#schema-automation)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateautomation"></a>

### Update an automation

`PATCH /v1/automations/{automation_id}`

- Operation: `updateAutomation`
- CLI: `mailgoose automation rename`, `mailgoose automation trigger`, `mailgoose automation update`

Renames the automation, or sets its draft's trigger (null clears
it) or `reentry`. A change to the trigger or `reentry` counts a new
`draft_version`; a rename doesn't. On an active or paused automation
the change is to its draft, which reaches runs only once it's
published. The trigger follows the same rules as on
`createAutomation`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, required): [UpdateAutomationRequest](#schema-updateautomationrequest)

Responses:

- `200`: The automation as it now is. [Automation](#schema-automation)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `automation_exists`: the account already has an automation with that name, ignoring case. `automation_limit`: the account has as many automations as its plan allows; `details.limit` is the limit and `details.count` the automations now. [Error](#schema-error)
- `422`: The automation can't be saved: `invalid_automation_name`, `invalid_definition` (the document or trigger is malformed; `message` names the place, such as `trigger.tag_id`, and `details.path` holds it), or a trigger naming a tag or form that isn't one of the account's: `unknown_tag` or `unknown_form`, with `details.field` and `details.id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deleteautomation"></a>

### Delete an automation

`DELETE /v1/automations/{automation_id}`

- Operation: `deleteAutomation`
- CLI: `mailgoose automation delete`

Deletes a draft or paused automation and its published versions,
which can't be undone. Its runs in progress end
(`automation_deleted`), and its copies still queued are skipped,
with their credits back. An active one is a 409
`automation_active`: pause it first.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `204`: Deleted.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `automation_active`: the automation is on; pause it before deleting it. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getautomationdefinition"></a>

### Export an automation's draft

`GET /v1/automations/{automation_id}/definition`

- Operation: `getAutomationDefinition`
- CLI: `mailgoose automation export`

The draft's whole definition document and its `draft_version`.
Sending the `definition` back with replaceAutomationDefinition
saves it unchanged.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `200`: The draft's definition. [AutomationDefinitionExport](#schema-automationdefinitionexport)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-replaceautomationdefinition"></a>

### Replace an automation's whole draft

`PUT /v1/automations/{automation_id}/definition`

- Operation: `replaceAutomationDefinition`
- CLI: `mailgoose automation import`

Replaces the draft with the `definition` given, checked whole, if
`draft_version` is still the draft's (409 `version_conflict`
otherwise). Steps keep the ids they bring; a step without an `id`
gets a new one. An id this automation once had for a step that's in
neither its draft nor its live version is refused, since step ids
are never reused. A malformed document is a 422
`invalid_definition` naming the place; an unfinished one saves,
with its gaps in `problems`. A new trigger's tag or form must be
one of the account's (`unknown_tag`, `unknown_form`). A definition
that's the same as the draft saves nothing and keeps the
`draft_version`. On an active or paused automation this is its
draft, which reaches runs only once it's published.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, required): [ReplaceAutomationDefinitionRequest](#schema-replaceautomationdefinitionrequest)

Responses:

- `200`: The automation with its new draft. [Automation](#schema-automation)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the automation's draft changed since the `draft_version` given was read, and nothing changed. `details.current_draft_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: The automation can't be saved: `invalid_automation_name`, `invalid_definition` (the document or trigger is malformed; `message` names the place, such as `trigger.tag_id`, and `details.path` holds it), or a trigger naming a tag or form that isn't one of the account's: `unknown_tag` or `unknown_form`, with `details.field` and `details.id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-addautomationstep"></a>

### Add a step

`POST /v1/automations/{automation_id}/steps`

- Operation: `addAutomationStep`
- CLI: `mailgoose automation step add`

Adds one step to the draft. Where it goes: `after` a step (right
after it, on its path), or first on a `path`: `trigger` for the
trigger's path, or an if/else's id and `:yes` or `:no`. With
neither it goes last on the trigger's path. An if/else goes only at
the end of a path, and nothing goes after one (422
`invalid_position`). The step is checked as in a whole document
and may be incomplete; leave out its `id`, and those of any steps
on a new if/else's paths, to get new ones (ids are never reused).
`draft_version` is the draft's version when you read it (409
`version_conflict` if it changed since).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, required): [AddAutomationStepRequest](#schema-addautomationsteprequest)

Responses:

- `201`: The step as saved, where it is, and the automation with its new draft version. [AutomationStepChange](#schema-automationstepchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `version_conflict`: the automation's draft changed since the `draft_version` given was read, and nothing changed. `details.current_draft_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_definition`: the step or the fields break the schema, or the change would (more than 50 steps, if/else more than 5 deep); `details.path` names the place, such as `step.amount`. `invalid_position`: the place can't be used, such as `after` a step that isn't there, anything after an if/else, an if/else anywhere but the end of a path, or a move onto another path. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateautomationstep"></a>

### Change a step's settings

`PATCH /v1/automations/{automation_id}/steps/{step_id}`

- Operation: `updateAutomationStep`
- CLI: `mailgoose automation step update`

Sets the step's settings given in `fields` (as the step shows them,
such as `email_id`, `amount` and `unit`, `tag_id`, or an if/else's
whole `condition`; null clears one) and leaves the rest. Its `id`
and `type` can't change, and an if/else's `yes` and `no` paths
change a step at a time. `draft_version` works as in
addAutomationStep.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |
| `step_id` | path | [AutomationStepId](#schema-automationstepid) | yes | The step's `id`. |

Request body (`application/json`, required): [UpdateAutomationStepRequest](#schema-updateautomationsteprequest)

Responses:

- `200`: The step as saved, where it is, and the automation. [AutomationStepChange](#schema-automationstepchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such automation in this account. `step_not_found`: its draft has no step with that id. [Error](#schema-error)
- `409`: `version_conflict`: the automation's draft changed since the `draft_version` given was read, and nothing changed. `details.current_draft_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_definition`: the step or the fields break the schema, or the change would (more than 50 steps, if/else more than 5 deep); `details.path` names the place, such as `step.amount`. `invalid_position`: the place can't be used, such as `after` a step that isn't there, anything after an if/else, an if/else anywhere but the end of a path, or a move onto another path. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-removeautomationstep"></a>

### Remove a step

`DELETE /v1/automations/{automation_id}/steps/{step_id}`

- Operation: `removeAutomationStep`
- CLI: `mailgoose automation step remove`

Removes the step from the draft; an if/else takes the steps on its
paths with it. Their ids are never given out again. An `opened` or
`clicked` condition that named a removed send step shows a
`step_not_before` problem. `draft_version` works as in
addAutomationStep.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |
| `step_id` | path | [AutomationStepId](#schema-automationstepid) | yes | The step's `id`. |
| `draft_version` | query | integer | yes | The draft's version when you read it. |

Responses:

- `200`: The ids of the steps removed, and the automation. [AutomationStepRemoval](#schema-automationstepremoval)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such automation in this account. `step_not_found`: its draft has no step with that id. [Error](#schema-error)
- `409`: `version_conflict`: the automation's draft changed since the `draft_version` given was read, and nothing changed. `details.current_draft_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-moveautomationstep"></a>

### Move a step along its path

`POST /v1/automations/{automation_id}/steps/{step_id}/move`

- Operation: `moveAutomationStep`
- CLI: `mailgoose automation step move`

Moves the step, and an if/else's paths with it, `after` another
step on the same path, or first on it (`path`, which must be the
step's own). A step can't move to another path, such as from the
trigger's path onto an if/else's (422 `invalid_position`): remove
it and add it there. An if/else stays the last step of its path.
`draft_version` works as in addAutomationStep.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |
| `step_id` | path | [AutomationStepId](#schema-automationstepid) | yes | The step's `id`. |

Request body (`application/json`, required): [MoveAutomationStepRequest](#schema-moveautomationsteprequest)

Responses:

- `200`: The step where it now is, and the automation. [AutomationStepChange](#schema-automationstepchange)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such automation in this account. `step_not_found`: its draft has no step with that id. [Error](#schema-error)
- `409`: `version_conflict`: the automation's draft changed since the `draft_version` given was read, and nothing changed. `details.current_draft_version` is its version now; read it again and redo the change. [Error](#schema-error)
- `422`: `invalid_definition`: the step or the fields break the schema, or the change would (more than 50 steps, if/else more than 5 deep); `details.path` names the place, such as `step.amount`. `invalid_position`: the place can't be used, such as `after` a step that isn't there, anything after an if/else, an if/else anywhere but the end of a path, or a move onto another path. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-activateautomation"></a>

### Turn an automation on, after confirmation

`POST /v1/automations/{automation_id}/activate`

- Operation: `activateAutomation`
- CLI: `mailgoose automation activate`
- Needs a `full`-scope key

Turning on takes two calls, as a campaign launch does.

1. Without `confirm`, nothing changes. The automation is checked
   the way a launch checks a campaign: its draft has no
   `problems`, each send step's email passes the launch's email
   checks and the link check, and the account may launch. If it
   can, the answer is a 409 `confirmation_required` whose
   `details.summary` has the trigger, the emails, the longest path
   and any warnings, and `details.code` a one-time code. If it
   can't, a 422 `not_ready` lists every reason, each with the
   `step_id` it's on where it's on one.
2. Show the summary to the person. Only after they say yes, call
   again with `confirm` set to the code. In one transaction the
   draft becomes version 1, each send step's email is copied into
   its backing campaign (later edits to the email change nothing
   sent until the automation is published again) and the
   automation becomes `active`. Runs start from the next trigger;
   contacts that already match don't start one.

The code lasts 15 minutes, works once, allows 5 wrong tries, and
stops working if the draft or one of its emails changes. Only a
draft automation can be turned on (409 `automation_status`); an
active or paused one publishes its changes instead. An account in
test mode can turn automations on: their copies go only to its test
addresses and its owner, and the rest are skipped. A draft-scope
key gets a 403.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, optional): [ConfirmAutomationRequest](#schema-confirmautomationrequest)

Responses:

- `200`: Turned on. [AutomationPublished](#schema-automationpublished)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `confirmation_required`: nothing changed. `details.summary` is what the person confirms: `automation_id`, `name`, `action` (`activate`, `publish` or `resume`), `trigger`, `steps` (how many), `emails` (each send step's `step_id`, `email_id`, `name`, `subject`, `email_version`, `from`, `reply_to`, `shared_domain`, `sender`, `tracking`, and `changed`: true when the step was published before with another email or version), `longest_path` (the way through that takes longest: its `steps`, `emails` and `wait_minutes`), `draft_version`, `live_version`, `removed_steps` and `runs_ending` (live steps the draft removes, and the runs on them that would end), `runs_active`, `test_mode` (only test addresses and the owner get the emails) and `warnings` (the email check's warnings, each with its `step_id`). `details.code` is the code that goes ahead once they say yes, and `details.expires_at` when it stops working. `automation_status`: the automation's status doesn't allow it; `details.status` is its status. `no_changes`: there's nothing to publish. [Error](#schema-error)
- `422`: `not_ready`: the automation can't be turned on or published; `details.problems` lists each reason with its `code`, `message`, `hint` and, for one on the trigger or a step, `step_id` (null for the trigger). The codes are the draft's `problems` (as on the Automation), a send step's email's launch problems (`missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `missing_subject`, `empty_email`, `invalid_html`, `merge_tag`, `check_failed`, and `unsafe_link`, which also pauses the account's sending), and the account's (`account_paused`, `account_suspended`, `account_in_review`, `signup_rejected`, `subscription_past_due`, `new_terms_not_accepted`, `over_contact_limit`), as for launchCampaign. `invalid_confirmation`: the code can't be used; `details.reason` is `no_code`, `expired`, `wrong`, `too_many_attempts` or `changed` (the draft or an email changed since the summary). Ask for a new summary. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-publishautomation"></a>

### Publish an automation's changes, after confirmation

`POST /v1/automations/{automation_id}/publish`

- Operation: `publishAutomation`
- CLI: `mailgoose automation publish`
- Needs a `full`-scope key

Publishes an active or paused automation's draft as a new version,
in the same two calls, with the same checks and code, as
activateAutomation. The summary also says which live steps the
draft removes (`removed_steps`) and how many runs sit on them
(`runs_ending`): publishing ends those runs (`step_removed`). Every
other run carries on in the new version from the step it's on, and
a wait keeps the due time it had. Each send step's email is copied
again, so an email edited since the last publish
(`email_changed_since_publish`) goes out as it is now. A paused
automation stays paused.

Nothing to publish (the draft is the live version and no email
changed) is a 409 `no_changes`; a draft automation is a 409
`automation_status` (turn it on instead). A draft-scope key gets a
403.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, optional): [ConfirmAutomationRequest](#schema-confirmautomationrequest)

Responses:

- `200`: Published. [AutomationPublished](#schema-automationpublished)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `confirmation_required`: nothing changed. `details.summary` is what the person confirms: `automation_id`, `name`, `action` (`activate`, `publish` or `resume`), `trigger`, `steps` (how many), `emails` (each send step's `step_id`, `email_id`, `name`, `subject`, `email_version`, `from`, `reply_to`, `shared_domain`, `sender`, `tracking`, and `changed`: true when the step was published before with another email or version), `longest_path` (the way through that takes longest: its `steps`, `emails` and `wait_minutes`), `draft_version`, `live_version`, `removed_steps` and `runs_ending` (live steps the draft removes, and the runs on them that would end), `runs_active`, `test_mode` (only test addresses and the owner get the emails) and `warnings` (the email check's warnings, each with its `step_id`). `details.code` is the code that goes ahead once they say yes, and `details.expires_at` when it stops working. `automation_status`: the automation's status doesn't allow it; `details.status` is its status. `no_changes`: there's nothing to publish. [Error](#schema-error)
- `422`: `not_ready`: the automation can't be turned on or published; `details.problems` lists each reason with its `code`, `message`, `hint` and, for one on the trigger or a step, `step_id` (null for the trigger). The codes are the draft's `problems` (as on the Automation), a send step's email's launch problems (`missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `missing_subject`, `empty_email`, `invalid_html`, `merge_tag`, `check_failed`, and `unsafe_link`, which also pauses the account's sending), and the account's (`account_paused`, `account_suspended`, `account_in_review`, `signup_rejected`, `subscription_past_due`, `new_terms_not_accepted`, `over_contact_limit`), as for launchCampaign. `invalid_confirmation`: the code can't be used; `details.reason` is `no_code`, `expired`, `wrong`, `too_many_attempts` or `changed` (the draft or an email changed since the summary). Ask for a new summary. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-pauseautomation"></a>

### Pause an automation

`POST /v1/automations/{automation_id}/pause`

- Operation: `pauseAutomation`
- CLI: `mailgoose automation pause`

Pauses an active automation: no new runs start (triggers while it's
paused are dropped, not kept for later), runs in progress hold where
they are, and copies already queued wait, then are skipped if still
waiting 7 days after they were queued. Waits keep counting. A paused
automation is answered as it is; a draft is a 409
`automation_status`. Its draft can still be edited, and
resumeAutomation turns it back on.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `200`: The automation, paused. [Automation](#schema-automation)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `automation_status`: the automation's status doesn't allow it, such as pausing a draft; `details.status` is its status. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-resumeautomation"></a>

### Resume a paused automation

`POST /v1/automations/{automation_id}/resume`

- Operation: `resumeAutomation`
- CLI: `mailgoose automation resume`
- Needs a `full`-scope key

Turns a paused automation back on. When it has changes waiting (its
draft differs from the live version, or a send step's email changed
since it was published), resuming publishes them, in the same two
calls, with the same checks and code, as publishAutomation. Without
changes it needs no code: the draft and the account are checked,
and it's `active` at once. Steps that came due while it was paused
run straight away. An automation paused by a suspension
(`paused_reason` `suspended`) stays paused once the suspension is
lifted, until it's resumed. An active automation is answered as it
is (`published` false); a draft is a 409 `automation_status`. A
draft-scope key gets a 403.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, optional): [ConfirmAutomationRequest](#schema-confirmautomationrequest)

Responses:

- `200`: Resumed, now or before. [AutomationPublished](#schema-automationpublished)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `confirmation_required`: nothing changed. `details.summary` is what the person confirms: `automation_id`, `name`, `action` (`activate`, `publish` or `resume`), `trigger`, `steps` (how many), `emails` (each send step's `step_id`, `email_id`, `name`, `subject`, `email_version`, `from`, `reply_to`, `shared_domain`, `sender`, `tracking`, and `changed`: true when the step was published before with another email or version), `longest_path` (the way through that takes longest: its `steps`, `emails` and `wait_minutes`), `draft_version`, `live_version`, `removed_steps` and `runs_ending` (live steps the draft removes, and the runs on them that would end), `runs_active`, `test_mode` (only test addresses and the owner get the emails) and `warnings` (the email check's warnings, each with its `step_id`). `details.code` is the code that goes ahead once they say yes, and `details.expires_at` when it stops working. `automation_status`: the automation's status doesn't allow it; `details.status` is its status. `no_changes`: there's nothing to publish. [Error](#schema-error)
- `422`: `not_ready`: the automation can't be turned on or published; `details.problems` lists each reason with its `code`, `message`, `hint` and, for one on the trigger or a step, `step_id` (null for the trigger). The codes are the draft's `problems` (as on the Automation), a send step's email's launch problems (`missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `missing_subject`, `empty_email`, `invalid_html`, `merge_tag`, `check_failed`, and `unsafe_link`, which also pauses the account's sending), and the account's (`account_paused`, `account_suspended`, `account_in_review`, `signup_rejected`, `subscription_past_due`, `new_terms_not_accepted`, `over_contact_limit`), as for launchCampaign. `invalid_confirmation`: the code can't be used; `details.reason` is `no_code`, `expired`, `wrong`, `too_many_attempts` or `changed` (the draft or an email changed since the summary). Ask for a new summary. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-discardautomationchanges"></a>

### Discard an automation's unpublished changes

`POST /v1/automations/{automation_id}/discard-changes`

- Operation: `discardAutomationChanges`
- CLI: `mailgoose automation discard-changes`

Sets an active or paused automation's draft back to its live
version, counting a new `draft_version`. A draft with no changes is
left as it is. A draft automation, never turned on, has nothing to
go back to: 409 `automation_status`. Emails edited since they were
published aren't changed back; publishing sends them as they are
now.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `200`: The automation, its draft now the live version. [Automation](#schema-automation)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `automation_status`: the automation's status doesn't allow it, such as pausing a draft; `details.status` is its status. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-testautomation"></a>

### Send a test of each of an automation's emails

`POST /v1/automations/{automation_id}/test`

- Operation: `testAutomation`
- CLI: `mailgoose automation test`

Sends each send step's email of the automation's draft (MG-143) to
one address, now, in path order (each step, then an if/else's Yes
path, then its No path), with no waits and no tags changed: nothing
about the automation or any contact changes, and it works whether
the automation is a draft, active or paused. Each copy is a test as
testCampaign sends one: `[Test] ` before the subject, an
unsubscribe link that only says it's a test, no credits (a tester's
own credits, MG-86, count per copy), and each copy counts toward the
50 test emails an account can send in any 24 hours; a test that
would go over sends nothing. `to` is one address with
testCampaign's rules (the owner's, which is the default, one on a
verified sending domain of the account, or, in test mode, a
confirmed test address). A send step that can't go (no email, or an
email that isn't ready to send or fails its check) is skipped and
listed with its `problems`; the rest still go. A draft with no send
step answers 422 `no_send_steps`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Request body (`application/json`, optional): [TestAutomationRequest](#schema-testautomationrequest)

Responses:

- `200`: Sent, each send step listed as sent or skipped. [AutomationTestResult](#schema-automationtestresult)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `no_send_steps`: the automation's draft has no step that sends an email, so there's nothing to test. `invalid_test`: `to` isn't an email address. `test_recipient_not_allowed`, `test_recipient_suppressed` and `test_mode`: `to` can't get tests, as for testCampaign; `details.address` names it. `tester_limit`: a tester account (MG-86) has ended, or the test needs more tester credits than are left; `details` as for testCampaign. [Error](#schema-error)
- `429`: `test_limit`: the account has sent 50 test emails in the last 24 hours; Retry-After says when enough have aged out. `rate_limited`: the API's request limit. [Error](#schema-error)
- `502`: `test_send_failed`: a copy was refused, by the send guard or the mail provider, or the provider didn't answer. Copies before it went; copies after it weren't tried. `details.address` is the copy's address, and `details.counted` is true when it still counts toward the day's tests because it may have gone (no answer); a refused copy, and the copies after it, don't count. For an automation's test, `details.step_id` names the step whose copy it was. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getautomationreport"></a>

### Get an automation's report

`GET /v1/automations/{automation_id}/report`

- Operation: `getAutomationReport`
- CLI: `mailgoose automation report`

What an automation did (MG-142). `all_time` counts every run (one
contact's way through it) and `last_30_days` the runs that started
in the last 30 days: how many started, how many are `active` now,
`completed` (reached the end of a path) and `exited` (ended early),
with `exited_by_reason`. `steps` are the live version's steps in
path order, each with how many runs `reached` it (whichever version
they were on, since a step's id is never reused) and how many are
on it now (`here_now`); an if/else adds how many went down its
`yes` and `no` paths, and a send step its backing campaign's report
(`report`, the getCampaignReport numbers: copies sent, delivered,
bounced, complaints, unsubscribes, opens and clicks). A draft that
was never turned on has no steps yet. Counted when asked, from the
stored runs and events.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |

Responses:

- `200`: The report. [AutomationReport](#schema-automationreport)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listautomationruns"></a>

### List an automation's runs

`GET /v1/automations/{automation_id}/runs`

- Operation: `listAutomationRuns`
- CLI: `mailgoose automation runs`

The automation's runs, newest first: each contact's way through it,
with the step it's on (or stopped at), when it started and ended,
and why it ended early. `status` narrows the list to `active`,
`completed` or `exited` runs. A run whose contact was deleted since
keeps its place with `contact_id` and `email` null.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |
| `status` | query | [AutomationRunStatus](#schema-automationrunstatus) |  | Only runs with this status. |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of runs. [AutomationRunList](#schema-automationrunlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-removeautomationrun"></a>

### Take a contact out of an automation

`DELETE /v1/automations/{automation_id}/runs/{run_id}`

- Operation: `removeAutomationRun`
- CLI: `mailgoose automation runs remove`
- Needs a `full`-scope key

Ends an active run at once, `exited` with `end_reason` `removed`:
the contact takes no more steps. If it was waiting for its copy of
an email that's still queued, the copy is skipped and its credit
given back; a copy already being sent still goes. The contact can
go through the automation again only if it allows reentry and its
trigger happens again. A run taken out before is answered as it is;
one that ended otherwise is a 409 `run_ended`. A draft-scope key
gets a 403.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `automation_id` | path | string (uuid) | yes | The automation's `id`. |
| `run_id` | path | integer | yes | The run's `id`. |

Responses:

- `200`: The run, ended. [AutomationRun](#schema-automationrun)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: no automation with that id in this account; `run_not_found`: the automation has no run with that id. [Error](#schema-error)
- `409`: `run_ended`: the run already ended (completed, or exited for another reason); `details.status` and `details.end_reason` say how. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-forms"></a>

## Signup forms

<a id="op-listforms"></a>

### List signup forms

`GET /v1/forms`

- Operation: `listForms`
- CLI: `mailgoose form list`

The account's signup forms, newest first.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of forms. [FormList](#schema-formlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createform"></a>

### Create a signup form

`POST /v1/forms`

- Operation: `createForm`
- CLI: `mailgoose form create`

Makes a signup form. Parts left out take their defaults: an email
block and a "Subscribe" button, 420 pixels wide, double opt-in on,
and a success message and confirmation email that fit it. `blocks`
gives the whole layout instead; `fields` and `button_text` work as
in updateForm. Everyone who signs up gets the form's tags.
`mailgoose form embed` (getFormEmbed) gives the code to put it on a
site, and `hosted_url` is the form's own page, a link to share.

Request body (`application/json`, required): [CreateFormRequest](#schema-createformrequest)

Responses:

- `201`: The new form. [Form](#schema-form)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `422`: `invalid_form`: a part of the form breaks a rule; `details.field` names it (such as `redirect_url`, `fields[1].name` or `blocks[3].options`); a text or consent link that isn't a full web address, or that a merge tag decides, is one too (`blocks[2].text`). `unknown_tag`: a tag id, in `tag_ids` or a tag choice, isn't one of the account's tags. `unknown_field`: a `field` or `hidden` block's key isn't one of the account's contact fields. Both give the place in `details.field` when it's a block's. `unsafe_link`: a text or consent link is on Google's phishing and malware lists, as the email check finds them; `details.field` and `details.url` name it. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getform"></a>

### Get a signup form

`GET /v1/forms/{form_id}`

- Operation: `getForm`
- CLI: `mailgoose form get`, `mailgoose form update`

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `form_id` | path | string (uuid) | yes | The form's `id`. |

Responses:

- `200`: The form. [Form](#schema-form)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updateform"></a>

### Change a signup form

`PATCH /v1/forms/{form_id}`

- Operation: `updateForm`
- CLI: `mailgoose form update`

Changes the parts given; the rest stay. `blocks` and `tag_ids`
replace the whole list: get the form, change its `blocks`, and send
them back with the `version` you read, so a save made elsewhere in
between answers 409 `form_changed` instead of being lost (without
`version` the change is saved whatever the version). Blocks sent
with an `id` keep it; new blocks get one.

`fields` and `button_text` still work, after `blocks` when both are
given: `fields` adds, relabels or removes the email, first name and
last name blocks (a new one goes just before the button) and leaves
every other block where it is; `button_text` sets the button's
words. With `blocks`, a `fields` or `button_text` that's what the
form has now changes nothing, so a form as getForm gives it can be
sent back with only its blocks changed. An empty `redirect_url`
removes it, so the form shows its success message instead. Embed code already on a site keeps
working, but shows the fields it was made with until it's replaced;
the hosted page shows the saved form at once. `hosted` switches the
page on or off, and `page_title` sets its title.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `form_id` | path | string (uuid) | yes | The form's `id`. |

Request body (`application/json`, required): [UpdateFormRequest](#schema-updateformrequest)

Responses:

- `200`: The changed form. [Form](#schema-form)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `form_changed`: the form was saved since the `version` given, so nothing changed. `details.current_version` is its version now; get the form again and make the change on that. [Error](#schema-error)
- `422`: `invalid_form`: a part of the form breaks a rule; `details.field` names it (such as `redirect_url`, `fields[1].name` or `blocks[3].options`); a text or consent link that isn't a full web address, or that a merge tag decides, is one too (`blocks[2].text`). `unknown_tag`: a tag id, in `tag_ids` or a tag choice, isn't one of the account's tags. `unknown_field`: a `field` or `hidden` block's key isn't one of the account's contact fields. Both give the place in `details.field` when it's a block's. `unsafe_link`: a text or consent link is on Google's phishing and malware lists, as the email check finds them; `details.field` and `details.url` name it. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deleteform"></a>

### Delete a signup form

`DELETE /v1/forms/{form_id}`

- Operation: `deleteForm`
- CLI: `mailgoose form delete`

Deletes the form. Contacts who signed up with it stay, and its embed
code stops taking signups.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `form_id` | path | string (uuid) | yes | The form's `id`. |

Responses:

- `204`: Deleted.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getformembed"></a>

### Get a signup form's embed code

`GET /v1/forms/{form_id}/embed`

- Operation: `getFormEmbed`
- CLI: `mailgoose form embed`

The code to paste into a site. `html` is a plain HTML form that
posts to `action_url` and works without JavaScript; it carries a
hidden honeypot field (`website`) and a signed timestamp (`_mg_ts`)
that submissions are checked against. `script` is optional: pasted
after the form, it posts in the page and shows the success message
there instead of leaving the page. Labels and the button take the
site's own fonts.

The form's blocks are drawn in order. Inputs post as `email`,
`first_name`, `last_name` and `field_<key>` for a contact field (a
dropdown is a `select` whose first option is empty); tag choices are
tick boxes named `tags`, one for each tag id; consent is a tick box
posting `consent=yes`. A hidden value has no input: the server
applies it to every signup. A post may also be JSON with the same
names, `tags` a list and `consent` `"yes"` or `true`.
`hosted_url` is the form's own page, which draws the same form.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `form_id` | path | string (uuid) | yes | The form's `id`. |

Responses:

- `200`: The embed code. [FormEmbed](#schema-formembed)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-admin"></a>

## Operator tools (mailgoose staff only)

<a id="op-findadminaccounts"></a>

### Find accounts (admin)

`GET /v1/admin/accounts`

- Operation: `findAdminAccounts`
- CLI: `mailgoose admin find`
- Needs a `full`-scope key

mailgoose staff only (OPS-6): accounts whose id is `q`, or whose
owner's address, name or sending domain contains it. At most `limit`
of them, newest first; there's no next page. Admin endpoints need a
signed-in admin (a CLI token or web session, not an API key) and
answer 403 `admin_only` to anyone else.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `q` | query | string |  | An account id, or part of an address, name or domain. Required; the endpoint answers 400 `invalid_parameter` without it (it's checked after the caller is, so others get 401 or 403 first). |
| `limit` | query | integer |  | Items per page. |

Responses:

- `200`: The accounts found. [AdminAccountList](#schema-adminaccountlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getadminaccount"></a>

### Look at an account (admin)

`GET /v1/admin/accounts/{account_id}`

- Operation: `getAdminAccount`
- CLI: `mailgoose admin account`
- Needs a `full`-scope key

mailgoose staff only: an account's owner, pause, send limit, credits,
last 30 days' bounces and complaints, held imports and live
campaigns.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-pauseaccount"></a>

### Pause an account's sending (admin)

`POST /v1/admin/accounts/{account_id}/pause`

- Operation: `pauseAccount`
- CLI: `mailgoose admin pause`
- Needs a `full`-scope key

mailgoose staff only, the kill switch for an account (CMP-8): nothing
more is sent from it, from the next copy on. Its campaigns stay as
they are and carry on when it's unpaused. `reason` is logged and
shown to the account as why. Pausing a paused account replaces the
reason.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-unpauseaccount"></a>

### Let an account send again (admin)

`POST /v1/admin/accounts/{account_id}/unpause`

- Operation: `unpauseAccount`
- CLI: `mailgoose admin unpause`
- Needs a `full`-scope key

mailgoose staff only: lifts a pause, an admin's or an automatic one.
The account's sending campaigns carry on where they stopped.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-suspendaccount"></a>

### Suspend an account (admin)

`POST /v1/admin/accounts/{account_id}/suspend`

- Operation: `suspendAccount`
- CLI: `mailgoose admin suspend`
- Needs a `full`-scope key

mailgoose staff only (MG-65): for abuse, when a pause isn't enough.
Revokes every API key and CLI login, ends web sessions, cancels
scheduled campaigns and stops sending ones before their next batch
(their unsent reservations come back); signup forms stop taking
signups. The owner can still sign in to a read-only page that says
why and exports their contacts and campaigns for 30 days. The owner
gets an email saying why and how to appeal; the operators get one
too. Credits stay as they are. The reason is logged and shown to the
account. An account that's suspended already answers 409
`account_suspended`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `account_suspended`: the account is suspended already. `account_not_suspended`: the account isn't suspended. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-unsuspendaccount"></a>

### Lift a suspension (admin)

`POST /v1/admin/accounts/{account_id}/unsuspend`

- Operation: `unsuspendAccount`
- CLI: `mailgoose admin unsuspend`
- Needs a `full`-scope key

mailgoose staff only (MG-65): the account can sign in and send
again. Its API keys and CLI logins stay revoked, so the owner makes
new ones; its stopped campaigns stay stopped, and a pause stays
until it's lifted with `unpauseAccount`. A rejected sign-up review
stays rejected (MG-106): the account can't launch campaigns or take
form signups until `approveSignup`. An account that isn't
suspended answers 409 `account_not_suspended`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `account_suspended`: the account is suspended already. `account_not_suspended`: the account isn't suspended. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listsignupreviews"></a>

### List sign-ups waiting for review (admin)

`GET /v1/admin/signups`

- Operation: `listSignupReviews`
- CLI: `mailgoose admin signups`
- Needs a `full`-scope key

mailgoose staff only (MG-66): accounts waiting for their sign-up
review, oldest first, with what flagged them (`review_flags`). At
most `limit` of them; there's no next page. Which new accounts wait
depends on the server's `SIGNUP_REVIEW` setting: all of them, only
flagged ones, or none.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |

Responses:

- `200`: The accounts waiting. [AdminAccountList](#schema-adminaccountlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-approvesignup"></a>

### Approve a sign-up (admin)

`POST /v1/admin/accounts/{account_id}/approve-signup`

- Operation: `approveSignup`
- CLI: `mailgoose admin approve-signup`
- Needs a `full`-scope key

mailgoose staff only (MG-66): the account stops waiting for review
and can launch campaigns and take form signups. A rejected sign-up
can be approved too (MG-106); that doesn't lift its suspension,
which `unsuspendAccount` does. An account whose review neither
waits nor was rejected answers 409 `signup_not_waiting`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `signup_not_waiting`: the account isn't waiting for its sign-up review (or, to approve, its review neither waits nor was rejected). [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-rejectsignup"></a>

### Reject a sign-up (admin)

`POST /v1/admin/accounts/{account_id}/reject-signup`

- Operation: `rejectSignup`
- CLI: `mailgoose admin reject-signup`
- Needs a `full`-scope key

mailgoose staff only (MG-66): the account is rejected and suspended,
exactly as `suspendAccount` does, with the reason shown to its owner.
An account that isn't waiting answers 409 `signup_not_waiting`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `signup_not_waiting`: the account isn't waiting for its sign-up review (or, to approve, its review neither waits nor was rejected). [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listtestmodeaccounts"></a>

### List accounts in test mode (admin)

`GET /v1/admin/test-mode`

- Operation: `listTestModeAccounts`
- CLI: `mailgoose admin test-mode`
- Needs a `full`-scope key

mailgoose staff only (MG-80): accounts in test mode, oldest first,
with how many test addresses each has confirmed and pending. Closed
accounts are left out. At most `limit` of them; there's no next
page. New accounts start in test mode while the server's
`NEW_ACCOUNTS_TEST_MODE` setting is on.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |

Responses:

- `200`: The accounts in test mode. [AdminAccountList](#schema-adminaccountlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getdeliverabilityreport"></a>

### Per-customer deliverability report (admin)

`GET /v1/admin/deliverability`

- Operation: `getDeliverabilityReport`
- CLI: `mailgoose admin deliverability`
- Needs a `full`-scope key

mailgoose staff only (MG-82): every account that sent campaign email
in the last 7 days, or had a hard bounce or complaint reported in
them, with its copies sent, hard bounces and complaints (and their
rates) over the last 24 hours and 7 days. Counted from `send_events`
and `campaign_recipients` exactly as the daily digest counts the
platform's rates: copies sent in the window, and the distinct
recipients whose hard bounce or complaint was reported in it.

Worst first: the accounts over the early warning over 7 days
(`over_warning`) first, then by how far their 7-day rates are over
the early-warning thresholds, then their 24-hour rates, then the
most copies sent. Each row says whether the account is paused,
suspended, throttled or in test mode. At most `limit` rows; `total`
counts them all, and there's no next page.

`send_throughput` (MG-91) is how fast campaign copies went out over
the last 24 hours, across every account, against the configured
`SEND_RATE_PER_SECOND`: measured from each send batch's run in the
worker, SES mailbox simulator copies included.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |

Responses:

- `200`: The report. [AdminDeliverabilityReport](#schema-admindeliverabilityreport)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getstoragereport"></a>

### Table sizes (admin)

`GET /v1/admin/storage`

- Operation: `getStorageReport`
- CLI: `mailgoose admin storage`
- Needs a `full`-scope key

mailgoose staff only (MG-95): the database's table sizes, for
watching storage grow. Every copy sent is one `campaign_recipients`
row and one or two `send_events` rows, kept 12 months, so those two
come first; then the largest other tables. At most `limit` tables;
`total` counts every table and `total_bytes` adds up all their
sizes, and there's no next page.

`total_bytes` is `pg_total_relation_size`: the table with its
indexes and TOAST. `row_estimate` is the planner's estimate
(`pg_class.reltuples`), as fresh as the table's last ANALYZE, and
null for a table never analysed; it isn't an exact count. The
change is against the sizes the daily digest job recorded on
`compared_with_day`, 7 days before today (UTC); it's null where
there's no record from that day (the job runs only with an ops
address set, and keeps 8 weeks).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | How many tables to list, `campaign_recipients` and `send_events` included. |

Responses:

- `200`: The table sizes. [AdminStorageReport](#schema-adminstoragereport)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-allowfullsending"></a>

### Allow full sending (admin)

`POST /v1/admin/accounts/{account_id}/allow-full-sending`

- Operation: `allowFullSending`
- CLI: `mailgoose admin allow-full-sending`
- Needs a `full`-scope key

mailgoose staff only (MG-80): takes the account out of test mode,
so it can send to its whole audience. It doesn't approve a sign-up
review: an account still waiting for one can't launch to anyone but
its test addresses until it's approved too. An account with full
sending already answers 409 `sending_mode_unchanged`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `sending_mode_unchanged`: the account is in that sending mode already. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-settestmode"></a>

### Put an account in test mode (admin)

`POST /v1/admin/accounts/{account_id}/set-test-mode`

- Operation: `setTestMode`
- CLI: `mailgoose admin set-test-mode`
- Needs a `full`-scope key

mailgoose staff only (MG-80): from now on the account sends only to
its confirmed test addresses and its owner's own address. Copies of
a campaign already sending to anyone else are skipped, with their
credits given back. An account in test mode already answers 409
`sending_mode_unchanged`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `sending_mode_unchanged`: the account is in that sending mode already. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-granttester"></a>

### Make an account a tester account (admin)

`POST /v1/admin/accounts/{account_id}/grant-tester`

- Operation: `grantTester`
- CLI: `mailgoose admin tester grant`
- Needs a `full`-scope key

mailgoose staff only (MG-86): makes the account a tester account,
or sets a new end and credits for one already. A tester account
gets full sending and sends real campaigns within its limits (see
`TesterStatus`) until `until`, 30 days from now unless given. Its
credits are counted from when it first became a tester, so a
second grant extends it rather than starting afresh. Only an
account whose sign-up was approved, or never held for review, and
that isn't suspended can be one.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [GrantTesterRequest](#schema-granttesterrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `signup_not_approved`: the account's sign-up review (MG-66) waits or was rejected, so it can't be a tester. `account_suspended`: the account is suspended. `not_tester`: revoking an account that isn't a tester account. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-revoketester"></a>

### End a tester account (admin)

`POST /v1/admin/accounts/{account_id}/revoke-tester`

- Operation: `revokeTester`
- CLI: `mailgoose admin tester revoke`
- Needs a `full`-scope key

mailgoose staff only (MG-86): ends the account's tester state and
puts it in test mode (MG-80), so from now on it sends only to its
confirmed test addresses and its owner's own address; copies of a
campaign already sending to anyone else are skipped, with their
credits given back. `allowFullSending` makes it a customer
afterwards. An account that isn't a tester answers 409 `not_tester`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: The account. [AdminAccount](#schema-adminaccount)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `signup_not_approved`: the account's sign-up review (MG-66) waits or was rejected, so it can't be a tester. `account_suspended`: the account is suspended. `not_tester`: revoking an account that isn't a tester account. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-grantcredits"></a>

### Grant credits (admin)

`POST /v1/admin/accounts/{account_id}/credits`

- Operation: `grantCredits`
- CLI: `mailgoose admin grant-credits`
- Needs a `full`-scope key

mailgoose staff only: gives the account credits, which last 24
months like bought ones. They show in its history as a `grant`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | path | string (uuid) | yes | The account's `id`. |

Request body (`application/json`, required): [GrantCreditsRequest](#schema-grantcreditsrequest)

Responses:

- `200`: Granted. [CreditGrant](#schema-creditgrant)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-stopcampaign"></a>

### Stop a campaign in flight (admin)

`POST /v1/admin/campaigns/{campaign_id}/stop`

- Operation: `stopCampaign`
- CLI: `mailgoose admin stop-campaign`
- Needs a `full`-scope key

mailgoose staff only, the kill switch for a campaign (CMP-8): a
scheduled, sending or paused campaign is cancelled where it stands.
Nobody else gets it, from the next copy on, and the credits for who's
left come back. Stopping a cancelled campaign changes nothing; one
that's a draft or finished answers 409 `campaign_locked`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `campaign_id` | path | string (uuid) | yes | The campaign's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: Stopped, now or before. [Campaign](#schema-campaign)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `campaign_locked`: only drafts can be changed, tested, launched or deleted; `details.status` is the campaign's status. `version_conflict`: the campaign changed since the version given; `details.current_version` is its version now. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-approveimport"></a>

### Approve a held import (admin)

`POST /v1/admin/imports/{import_id}/approve`

- Operation: `approveImport`
- CLI: `mailgoose admin approve-import`
- Needs a `full`-scope key

mailgoose staff only (CON-6): a held import's contacts can be mailed.
An import that isn't held answers 409 `import_not_held`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `import_id` | path | string (uuid) | yes | The import's `id`. |

Request body (`application/json`, required): [AdminReasonRequest](#schema-adminreasonrequest)

Responses:

- `200`: Approved. [ApprovedImport](#schema-approvedimport)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `import_not_held`: the import isn't waiting for approval. [Error](#schema-error)
- `422`: `invalid_admin_request`: `details.field` is `reason` (missing, or over 500 characters), `amount` (not 1 to 1,000,000), or for a tester grant `until` (passed, or over 366 days away) or `credits` (not 1 to 10,000). [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listadminactions"></a>

### The admin log (admin)

`GET /v1/admin/actions`

- Operation: `listAdminActions`
- CLI: `mailgoose admin log`
- Needs a `full`-scope key

mailgoose staff only: every admin action and automatic pause, newest
first, with who did it and why; for one account with `account_id`.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `account_id` | query | string (uuid) |  | Only this account's actions. |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of the log. [AdminActionList](#schema-adminactionlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-test-addresses"></a>

## test-addresses

<a id="op-listtestaddresses"></a>

### List test addresses

`GET /v1/test-addresses`

- Operation: `listTestAddresses`
- CLI: `mailgoose test-addresses list`, `mailgoose test-addresses remove`, `mailgoose test-addresses resend`

The account's test addresses (MG-80), oldest first: at most 5,
pending ones included, so there's no next page. While the account
is in test mode (`sending_mode` on the account) it can send only to
its `confirmed` test addresses and its owner's own sign-in address,
which is always allowed and isn't listed.

Responses:

- `200`: The account's test addresses. [TestAddressList](#schema-testaddresslist)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-addtestaddress"></a>

### Add a test address

`POST /v1/test-addresses`

- Operation: `addTestAddress`
- CLI: `mailgoose test-addresses add`
- Needs a `full`-scope key

Adds a test address (MG-80) and emails it a link to confirm it; it
counts once the link is used, within 7 days. An account keeps up to
5, pending ones included; remove one to free its slot. Addresses
are compared ignoring case. The owner's own sign-in address is
always allowed and can't be added.

Adding one emails someone, so it needs a full-scope key or a
sign-in (403 `insufficient_scope` for a draft-scope key). An
account sends at most 10 confirm emails in any 24 hours, adds and
resends alike, and removing an address gives none back (429
`test_address_rate_limited` with `Retry-After`).

Request body (`application/json`, required): [AddTestAddressRequest](#schema-addtestaddressrequest)

Responses:

- `201`: The new test address, pending until its link is used. [TestAddress](#schema-testaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `409`: `test_address_exists`: the account has that address already. `test_address_limit`: the account has 5 test addresses; remove one first. `test_address_confirmed`: the address is confirmed, so there's no link to resend. [Error](#schema-error)
- `422`: `invalid_email`: that isn't an email address. `test_address_is_owner`: the owner's own sign-in address is always allowed, so it needs no slot. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `test_address_email_failed`: the confirm email couldn't be sent. The address is kept, pending; resend its link in a minute. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-confirmtestaddress"></a>

### Confirm a test address

`POST /v1/test-addresses/confirm`

- Operation: `confirmTestAddress`
- CLI: `mailgoose test-addresses confirm`

Uses the token from a test address's confirm link (MG-80); the web
app's page at the link calls it. No credentials are needed: the
token is the proof. Using it again changes nothing and answers the
same. A token that isn't one is a 400 `invalid_token`; one for no
address (removed, or replaced by a newer link) a 404
`test_address_link_not_found`; one older than 7 days a 410
`test_address_link_expired`.

Request body (`application/json`, required): [ConfirmTestAddressRequest](#schema-confirmtestaddressrequest)

Responses:

- `200`: Confirmed. [ConfirmedTestAddress](#schema-confirmedtestaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `410`: `test_address_link_expired`: the link is older than 7 days. Resend it from the web app or with `mailgoose test-addresses resend`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-removetestaddress"></a>

### Remove a test address

`DELETE /v1/test-addresses/{test_address_id}`

- Operation: `removeTestAddress`
- CLI: `mailgoose test-addresses remove`

The address frees its slot, its link stops working, and test mode no longer sends to it.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `test_address_id` | path | string (uuid) | yes | The test address's `id`. |

Responses:

- `204`: Removed.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-resendtestaddress"></a>

### Resend a test address's confirm link

`POST /v1/test-addresses/{test_address_id}/resend`

- Operation: `resendTestAddress`
- CLI: `mailgoose test-addresses resend`
- Needs a `full`-scope key

Emails a pending test address a new confirm link, good for 7 days;
the old link stops working. At most once a minute per address (429
`test_address_resend_too_soon` with `Retry-After`), and it counts
toward the account's 10 confirm emails in any 24 hours (429
`test_address_rate_limited`). A confirmed address answers 409
`test_address_confirmed`. Needs a full-scope key or a sign-in.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `test_address_id` | path | string (uuid) | yes | The test address's `id`. |

Responses:

- `200`: The test address, with the new link's times. [TestAddress](#schema-testaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `test_address_exists`: the account has that address already. `test_address_limit`: the account has 5 test addresses; remove one first. `test_address_confirmed`: the address is confirmed, so there's no link to resend. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `test_address_email_failed`: the confirm email couldn't be sent. The address is kept, pending; resend its link in a minute. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-sender-addresses"></a>

## sender-addresses

<a id="op-listsenderaddresses"></a>

### List sender addresses

`GET /v1/sender-addresses`

- Operation: `listSenderAddresses`
- CLI: `mailgoose sender-addresses list`, `mailgoose sender-addresses remove`, `mailgoose sender-addresses resend`

The account's sender addresses (MG-85), oldest first: at most 10,
pending ones included, so there's no next page. A custom domain is
optional: when the server has shared sending on (`shared_address`
on the account isn't null), an email whose From isn't on a verified
domain of the account still sends if its From is a `confirmed`
sender address or the owner's own sign-in address, which always
counts and isn't listed. It then goes from the account's
`shared_address`, with replies to that address. A verified domain
of your own is still better for deliverability and trust.

Responses:

- `200`: The account's sender addresses. [SenderAddressList](#schema-senderaddresslist)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-addsenderaddress"></a>

### Add a sender address

`POST /v1/sender-addresses`

- Operation: `addSenderAddress`
- CLI: `mailgoose sender-addresses add`
- Needs a `full`-scope key

Adds a sender address (MG-85) and emails it a link to confirm the
account may send as it; it counts once the link is used, within 7
days. An account keeps up to 10, pending ones included; remove one
to free its slot. Addresses are compared ignoring case. The owner's
own sign-in address always counts and can't be added.

Adding one emails someone, so it needs a full-scope key or a
sign-in (403 `insufficient_scope` for a draft-scope key). An
account sends at most 10 sender address confirm emails in any 24
hours, adds and resends alike, and removing an address gives none
back (429 `sender_address_rate_limited` with `Retry-After`).

Request body (`application/json`, required): [AddSenderAddressRequest](#schema-addsenderaddressrequest)

Responses:

- `201`: The new sender address, pending until its link is used. [SenderAddress](#schema-senderaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `409`: `sender_address_exists`: the account has that address already. `sender_address_limit`: the account has 10 sender addresses; remove one first. `sender_address_confirmed`: the address is confirmed, so there's no link to resend. [Error](#schema-error)
- `422`: `invalid_email`: that isn't an email address. `sender_address_is_owner`: the owner's own sign-in address always counts, so it needs no slot. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `sender_address_email_failed`: the confirm email couldn't be sent. The address is kept, pending; resend its link in a minute. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-confirmsenderaddress"></a>

### Confirm a sender address

`POST /v1/sender-addresses/confirm`

- Operation: `confirmSenderAddress`
- CLI: `mailgoose sender-addresses confirm`

Uses the token from a sender address's confirm link (MG-85); the
web app's page at the link calls it. No credentials are needed: the
token is the proof. Using it again changes nothing and answers the
same. A token that isn't one is a 400 `invalid_token`; one for no
address (removed, or replaced by a newer link) a 404
`sender_address_link_not_found`; one older than 7 days a 410
`sender_address_link_expired`.

Request body (`application/json`, required): [ConfirmSenderAddressRequest](#schema-confirmsenderaddressrequest)

Responses:

- `200`: Confirmed. [ConfirmedSenderAddress](#schema-confirmedsenderaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `410`: `sender_address_link_expired`: the link is older than 7 days. Resend it from the web app or with `mailgoose sender-addresses resend`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-removesenderaddress"></a>

### Remove a sender address

`DELETE /v1/sender-addresses/{sender_address_id}`

- Operation: `removeSenderAddress`
- CLI: `mailgoose sender-addresses remove`

The address frees its slot, its link stops working, and the account
can no longer send as it from the shared domain. Campaigns already
sending from it stop going out.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `sender_address_id` | path | string (uuid) | yes | The sender address's `id`. |

Responses:

- `204`: Removed.
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-resendsenderaddress"></a>

### Resend a sender address's confirm link

`POST /v1/sender-addresses/{sender_address_id}/resend`

- Operation: `resendSenderAddress`
- CLI: `mailgoose sender-addresses resend`
- Needs a `full`-scope key

Emails a pending sender address a new confirm link, good for 7
days; the old link stops working. At most once a minute per address
(429 `sender_address_resend_too_soon` with `Retry-After`), and it
counts toward the account's 10 sender address confirm emails in any
24 hours (429 `sender_address_rate_limited`). A confirmed address
answers 409 `sender_address_confirmed`. Needs a full-scope key or a
sign-in.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `sender_address_id` | path | string (uuid) | yes | The sender address's `id`. |

Responses:

- `200`: The sender address, with the new link's times. [SenderAddress](#schema-senderaddress)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `insufficient_scope`: a draft-scope key can't do this; use a full-scope key or the web app. `cross_origin_request`: a browser sent this from another site. `admin_only`: only a signed-in mailgoose admin can do this. `account_suspended`: the account is suspended; see the API's description for what it can still do. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `sender_address_exists`: the account has that address already. `sender_address_limit`: the account has 10 sender addresses; remove one first. `sender_address_confirmed`: the address is confirmed, so there's no link to resend. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `502`: `sender_address_email_failed`: the confirm email couldn't be sent. The address is kept, pending; resend its link in a minute. [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="tag-segments"></a>

## segments

<a id="op-listsegments"></a>

### List segments

`GET /v1/segments`

- Operation: `listSegments`
- CLI: `mailgoose segment contacts`, `mailgoose segment delete`, `mailgoose segment get`, `mailgoose segment list`, `mailgoose segment update`

The account's saved segments by name, each with its conditions and
whether every one can still be used (`valid`, and `problems` for the
ones that can't).

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |
| `name` | query | string |  | Only the segment with this name, ignoring case. |

Responses:

- `200`: A page of segments. [SegmentList](#schema-segmentlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-createsegment"></a>

### Create a segment

`POST /v1/segments`

- Operation: `createSegment`
- CLI: `mailgoose segment create`

Saves a named set of conditions: tags, statuses, and the engagement
filters the contact list takes. A contact is in the segment when it
matches every condition. The segment is worked out each time it's
used, so it stays current. An account keeps up to 100 segments.

Request body (`application/json`, required): [CreateSegmentRequest](#schema-createsegmentrequest)

Responses:

- `201`: The new segment. [Segment](#schema-segment)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `409`: `segment_exists`: the account already has a segment with that name, ignoring case. `segment_limit`: the account has 100 segments, the most it can keep. [Error](#schema-error)
- `422`: The segment can't be saved: `invalid_segment_name`, `invalid_conditions` (a malformed condition; `message` says which), `no_conditions`, or a condition naming something it can't use: `unknown_tag`, `unknown_campaign`, `tracking_off` (a campaign sent without open and click tracking) or `report_archived` (a campaign whose raw events were deleted after 12 months). `details` holds the `condition` and the `id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-getsegment"></a>

### Get a segment

`GET /v1/segments/{segment_id}`

- Operation: `getSegment`
- CLI: `mailgoose segment get`

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `segment_id` | path | string (uuid) | yes | The segment's `id`. |

Responses:

- `200`: The segment. [Segment](#schema-segment)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-updatesegment"></a>

### Update a segment

`PATCH /v1/segments/{segment_id}`

- Operation: `updateSegment`
- CLI: `mailgoose segment update`

Renames the segment, replaces its conditions, or both. New
`conditions` replace the old ones whole; leave the field out to keep
them.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `segment_id` | path | string (uuid) | yes | The segment's `id`. |

Request body (`application/json`, required): [UpdateSegmentRequest](#schema-updatesegmentrequest)

Responses:

- `200`: The segment as it now is. [Segment](#schema-segment)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `segment_exists`: the account already has a segment with that name, ignoring case. `segment_limit`: the account has 100 segments, the most it can keep. [Error](#schema-error)
- `422`: The segment can't be saved: `invalid_segment_name`, `invalid_conditions` (a malformed condition; `message` says which), `no_conditions`, or a condition naming something it can't use: `unknown_tag`, `unknown_campaign`, `tracking_off` (a campaign sent without open and click tracking) or `report_archived` (a campaign whose raw events were deleted after 12 months). `details` holds the `condition` and the `id`. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-deletesegment"></a>

### Delete a segment

`DELETE /v1/segments/{segment_id}`

- Operation: `deleteSegment`
- CLI: `mailgoose segment delete`

Deletes the saved conditions; no contact changes. A segment that a
draft or scheduled campaign goes to can't be deleted: `409
segment_in_use` names the campaign. A campaign already sending or
sent keeps its recipients and loses the link.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `segment_id` | path | string (uuid) | yes | The segment's `id`. |

Responses:

- `204`: Deleted.
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `403`: `cross_origin_request`: a browser sent this from another site. Only the web app's own origin may change things with a session cookie. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `409`: `segment_in_use`: a draft or scheduled campaign goes to the segment; `details.campaign_id`, `details.campaign_name` and `details.status` name the first one. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="op-listsegmentcontacts"></a>

### List a segment's contacts

`GET /v1/segments/{segment_id}/contacts`

- Operation: `listSegmentContacts`
- CLI: `mailgoose segment contacts`

The contacts in the segment now, newest first as the contact list
is, with `count`, how many it has in all. A segment with a condition
it can't use (`valid: false`) answers 422 `segment_invalid` rather
than a list that would leave that condition out.

| Parameter | In | Type | Required | Description |
| --- | --- | --- | --- | --- |
| `segment_id` | path | string (uuid) | yes | The segment's `id`. |
| `limit` | query | integer |  | Items per page. |
| `cursor` | query | string |  | The `next_cursor` of the previous page. Leave it out for the first page. |

Responses:

- `200`: A page of the segment's contacts. [SegmentContactList](#schema-segmentcontactlist)
- `400`: The request is malformed. [Error](#schema-error)
- `401`: `unauthenticated`: no API key or session cookie, or the session has ended. `invalid_api_key`: the key is wrong or revoked. [Error](#schema-error)
- `404`: `not_found`: there's no such thing in this account. [Error](#schema-error)
- `422`: `segment_invalid`: a condition names a tag or campaign that's gone or can't be used now. `details.problems` lists them as the segment's `problems` does; update the segment's conditions to use it again. [Error](#schema-error)
- `429`: Rate limited (`rate_limited`), or, for an emailed code, too many wrong codes for the address (`too_many_wrong_codes`). [Error](#schema-error)
- `503`: `service_unavailable`: a dependency the endpoint needs (the database, or Amazon SES for domains) isn't configured or reachable. Try again later. [Error](#schema-error)

<a id="schemas"></a>

## Schemas

<a id="schema-contactstatus"></a>

### ContactStatus

Only `subscribed` contacts receive campaigns. `unconfirmed` is waiting
for double opt-in or permission; `bounced` and `complained` come from
Amazon SES.

Type: string: one of `unconfirmed`, `subscribed`, `unsubscribed`, `bounced`, `complained`

<a id="schema-contactsource"></a>

### ContactSource

How the contact was added. `manual` is the web app.

Type: string: one of `form`, `import`, `api`, `manual`

<a id="schema-contact"></a>

### Contact

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `email` | string (email) | yes | Stored in lower case. |
| `first_name` | string or null | yes |  |
| `last_name` | string or null | yes |  |
| `status` | [ContactStatus](#schema-contactstatus) | yes |  |
| `source` | [ContactSource](#schema-contactsource) | yes |  |
| `tags` | array of [TagRef](#schema-tagref) | yes | The contact's tags, by name. |
| `fields` | object | yes | The contact's values for the account's contact fields (`listContactFields`), by field `key`. A field with no value isn't here. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |
| `status_changed_at` | string (date-time) | yes |  |
| `automations` | array of [ContactAutomation](#schema-contactautomation) |  | Only from getContact: the automations the contact is in, or was in during the last 30 days, each with its newest run there, by the automation's name. Automations deleted since are left out. |

<a id="schema-contactcount"></a>

### ContactCount

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `count` | integer | yes | How many contacts match. |

<a id="schema-contactlist"></a>

### ContactList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Contact](#schema-contact) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createcontactrequest"></a>

### CreateContactRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | yes |  |
| `first_name` | string or null |  |  |
| `last_name` | string or null |  |  |
| `status` | string: one of `subscribed`, `unconfirmed`, `unsubscribed` |  | Use `unconfirmed` for someone who hasn't yet given permission to be mailed. |
| `source` | string: one of `api`, `manual` |  | `manual` is for contacts a person typed in; agents and scripts leave it out. |
| `fields` | [ContactFieldValues](#schema-contactfieldvalues) |  |  |

<a id="schema-updatecontactrequest"></a>

### UpdateContactRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string |  |  |
| `first_name` | string or null |  |  |
| `last_name` | string or null |  |  |
| `status` | string: one of `subscribed`, `unconfirmed`, `unsubscribed` |  |  |
| `fields` | [ContactFieldValues](#schema-contactfieldvalues) |  | Field values to change, by key. An empty string or `null` clears a value, and keys left out keep theirs. |

<a id="schema-contactdata"></a>

### ContactData

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `contact` | [Contact](#schema-contact) | yes |  |
| `tags` | array of object | yes |  |
| `import` | null or object | yes | The import that added the contact; null when none did. |
| `skipped_rows` | array of object | yes | Rows of the account's imports with this address that weren't added. |
| `consents` | array of object | yes | The contact's consent records, oldest first: each signup through a signup form, and for a contact an import added, the list source the import gave and when. |

<a id="schema-tagref"></a>

### TagRef

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |

<a id="schema-tag"></a>

### Tag

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `contact_count` | integer | yes | How many contacts have the tag, whatever their status. |
| `created_at` | string (date-time) | yes |  |

<a id="schema-taglist"></a>

### TagList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Tag](#schema-tag) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createtagrequest"></a>

### CreateTagRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | Unique in the account, ignoring case; one line, no commas. |

<a id="schema-renametagrequest"></a>

### RenameTagRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |

<a id="schema-tagdeleted"></a>

### TagDeleted

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `contacts_untagged` | integer | yes | How many contacts had the tag. |
| `campaigns_updated` | integer | yes | How many draft or scheduled campaigns had the tag among their recipients. |

<a id="schema-contactfield"></a>

### ContactField

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `key` | string | yes | What a contact's `fields` calls it. Worked out from the name when the field is made; a rename keeps it. |
| `name` | string | yes | The field's label, and its column's header in a contacts export. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-contactfieldlist"></a>

### ContactFieldList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [ContactField](#schema-contactfield) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createcontactfieldrequest"></a>

### CreateContactFieldRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | One line, unique in the account ignoring case, with at least one letter or digit; no two fields may work out to the same key. |

<a id="schema-renamecontactfieldrequest"></a>

### RenameContactFieldRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |

<a id="schema-contactfielddeleted"></a>

### ContactFieldDeleted

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `values_deleted` | integer | yes | How many contacts had a value for the field. |

<a id="schema-contactfieldvalues"></a>

### ContactFieldValues

Values for the account's contact fields, by field `key`. Values are
text, one line, at most 500 characters; an empty string or `null`
is no value. A key that isn't one of the account's fields is a 422
`unknown_field`.

Type: object

<a id="schema-contactfilter"></a>

### ContactFilter

Matches contacts as `listContacts` does; fields left out don't filter.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string |  |  |
| `name` | string |  |  |
| `status` | [ContactStatus](#schema-contactstatus) |  |  |
| `tag_id` | string (uuid) |  |  |

<a id="schema-contactselection"></a>

### ContactSelection

Exactly one of `contact_ids` and `filter`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `contact_ids` | array of string (uuid) |  |  |
| `filter` | [ContactFilter](#schema-contactfilter) |  |  |

<a id="schema-tagchange"></a>

### TagChange

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `matched` | integer | yes | How many of the account's contacts were selected. |
| `changed` | integer | yes | How many gained or lost the tag; the others already had it or didn't. |

<a id="schema-tagchangepreviewrequest"></a>

### TagChangePreviewRequest

The change, and the contacts chosen as for tagContacts: exactly one
of `contact_ids` and `filter`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `change` | string: one of `add`, `remove` | yes | `add` previews tagContacts; `remove` untagContacts. |
| `contact_ids` | array of string (uuid) |  |  |
| `filter` | [ContactFilter](#schema-contactfilter) |  |  |

<a id="schema-tagchangepreview"></a>

### TagChangePreview

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `matched` | integer | yes | How many of the account's contacts are selected. |
| `changed` | integer | yes | How many would gain or lose the tag. |
| `automations` | array of [TagChangeAutomation](#schema-tagchangeautomation) | yes | The active automations whose live trigger is this tag being added (or removed), by name; empty when none is. |

<a id="schema-tagchangeautomation"></a>

### TagChangeAutomation

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `contacts` | integer | yes | How many contacts would start a run: those that would change, are subscribed, have no run in it now, and never went through it or may go through it again. |

<a id="schema-segmentconditions"></a>

### SegmentConditions

What a contact must match to be in the segment: every condition
given. Give at least one. The engagement conditions work as the
contact list's filters of the same names do (`listContacts`).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `tag_ids` | array of string (uuid) |  | Tags the contact must have, every one. |
| `statuses` | array of [ContactStatus](#schema-contactstatus) |  | Statuses the contact may have; its status must be one of them. |
| `opened` | array of string (uuid) |  | Campaigns the contact opened, every one. |
| `not_opened` | array of string (uuid) |  | Campaigns the contact was delivered and didn't open, every one. |
| `clicked` | array of string (uuid) |  | Campaigns the contact clicked a link in, every one. |
| `not_clicked` | array of string (uuid) |  | Campaigns the contact was delivered and didn't click, every one. |
| `never_opened` | boolean |  | The contact was delivered a campaign sent with tracking on and opened none. |
| `never_clicked` | boolean |  | The contact was delivered a campaign sent with tracking on and clicked none. |
| `opened_within_days` | integer |  | The contact opened any campaign in the last this many days. |
| `clicked_within_days` | integer |  | The contact clicked any campaign in the last this many days. |

<a id="schema-segmentproblem"></a>

### SegmentProblem

A condition the segment can't use now.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `condition` | string: one of `tag_ids`, `opened`, `not_opened`, `clicked`, `not_clicked` | yes | The condition that names it. |
| `id` | string (uuid) | yes | The tag or campaign. |
| `code` | string: one of `tag_deleted`, `campaign_deleted`, `tracking_off`, `report_archived` | yes | `tag_deleted` and `campaign_deleted`: it's gone. `tracking_off`: the campaign is set to send without open and click tracking. `report_archived`: the campaign launched more than 12 months ago and its raw events were deleted. |

<a id="schema-segment"></a>

### Segment

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `conditions` | [SegmentConditions](#schema-segmentconditions) | yes |  |
| `valid` | boolean | yes | Whether every condition can be used now; false when `problems` lists any. |
| `problems` | array of [SegmentProblem](#schema-segmentproblem) | yes |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-segmentlist"></a>

### SegmentList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Segment](#schema-segment) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createsegmentrequest"></a>

### CreateSegmentRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | Unique in the account, ignoring case; one line. |
| `conditions` | [SegmentConditions](#schema-segmentconditions) | yes |  |

<a id="schema-updatesegmentrequest"></a>

### UpdateSegmentRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  |  |
| `conditions` | [SegmentConditions](#schema-segmentconditions) |  |  |

<a id="schema-segmentcontactlist"></a>

### SegmentContactList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Contact](#schema-contact) | yes |  |
| `next_cursor` | string or null | yes |  |
| `count` | integer | yes | How many contacts the segment has now, on every page. |

<a id="schema-automationstatus"></a>

### AutomationStatus

`draft`: edited freely, nothing runs. `active`: runs start when the
trigger fires. `paused`: no new runs, and runs in progress hold
where they are.

Type: string: one of `draft`, `active`, `paused`

<a id="schema-automationstepid"></a>

### AutomationStepId

A step's id, made by the server and never reused within the automation.

Type: string

<a id="schema-signeduptrigger"></a>

### SignedUpTrigger

A contact becomes subscribed through a signup form.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | yes |  |
| `form_id` | string (uuid) or null | yes | Only signups through this form; null (or left out) for any form. |

<a id="schema-tagtrigger"></a>

### TagTrigger

A contact gains (`tag_added`) or loses (`tag_removed`) a tag.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string: one of `tag_added`, `tag_removed` | yes |  |
| `tag_id` | string (uuid) or null | yes | The tag; null (or left out) until it's chosen, which shows as a `missing_tag` problem. |

<a id="schema-automationtrigger"></a>

### AutomationTrigger

What starts a run, by `type`.

Type: [SignedUpTrigger](#schema-signeduptrigger) or [TagTrigger](#schema-tagtrigger)

<a id="schema-sendemailstep"></a>

### SendEmailStep

Sends one of the account's emails to the contact.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `type` | string | yes |  |
| `email_id` | string (uuid) or null | yes | The email; null until it's chosen. |
| `tracking` | boolean | yes | Open and click tracking, on by default as for campaigns. |

<a id="schema-waitstep"></a>

### WaitStep

Holds the run for 1 minute to 365 days.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `type` | string | yes |  |
| `amount` | integer or null | yes | How many units; null until it's chosen. |
| `unit` | string: one of `minutes`, `hours`, `days` | yes |  |

<a id="schema-tagstep"></a>

### TagStep

Puts a tag on the contact (`add_tag`) or takes it off (`remove_tag`).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `type` | string: one of `add_tag`, `remove_tag` | yes |  |
| `tag_id` | string (uuid) or null | yes | The tag; null until it's chosen. |

<a id="schema-branchstep"></a>

### BranchStep

If/else: sends the contact down the `yes` or the `no` path by one
condition. It's always the last step of its path; each path goes on
with its own steps and ends on its own. If/else steps nest at most
5 deep.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `type` | string | yes |  |
| `condition` | [AutomationCondition](#schema-automationcondition) or null | yes | What it checks; null until it's chosen. |
| `yes` | array of [AutomationStep](#schema-automationstep) | yes | The steps for a contact that matches. |
| `no` | array of [AutomationStep](#schema-automationstep) | yes | The steps for a contact that doesn't. |

<a id="schema-automationstep"></a>

### AutomationStep

One step, by `type`.

Type: [SendEmailStep](#schema-sendemailstep) or [WaitStep](#schema-waitstep) or [TagStep](#schema-tagstep) or [BranchStep](#schema-branchstep)

<a id="schema-hastagcondition"></a>

### HasTagCondition

The contact has the tag.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | yes |  |
| `tag_id` | string (uuid) or null | yes |  |

<a id="schema-fieldcondition"></a>

### FieldCondition

The contact field is set (`field_set`) or empty (`field_empty`) on the contact.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string: one of `field_set`, `field_empty` | yes |  |
| `field_id` | string (uuid) or null | yes | The contact field's `id`. |

<a id="schema-fieldequalscondition"></a>

### FieldEqualsCondition

The contact field's value equals `value`, ignoring case and surrounding spaces.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | yes |  |
| `field_id` | string (uuid) or null | yes |  |
| `value` | string or null | yes | Kept trimmed; empty is no value yet. |

<a id="schema-engagementcondition"></a>

### EngagementCondition

The contact opened (`opened`) or clicked (`clicked`) the email of
an earlier send step on the same path. Only tracked opens and
clicks count, so that step needs tracking on.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string: one of `opened`, `clicked` | yes |  |
| `step_id` | [AutomationStepId](#schema-automationstepid) or null | yes |  |

<a id="schema-automationcondition"></a>

### AutomationCondition

What an if/else checks, by `type`. There are no negated conditions:
the `no` path is the negation.

Type: [HasTagCondition](#schema-hastagcondition) or [FieldCondition](#schema-fieldcondition) or [FieldEqualsCondition](#schema-fieldequalscondition) or [EngagementCondition](#schema-engagementcondition)

<a id="schema-automationdefinition"></a>

### AutomationDefinition

An automation's definition document: its trigger, whether a contact
may go through it more than once, and its steps, at most 50
counting those on if/else paths. Every setting is shown, with null
for one not chosen yet; the draft's `problems` list those gaps.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `trigger` | [AutomationTrigger](#schema-automationtrigger) or null | yes | Null until a trigger is chosen. |
| `reentry` | boolean | yes | Whether a contact can go through it more than once, starting again once its earlier run has ended. Off by default. |
| `steps` | array of [AutomationStep](#schema-automationstep) | yes |  |

<a id="schema-automationproblem"></a>

### AutomationProblem

A gap in the draft to fill before it can be turned on.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `step_id` | [AutomationStepId](#schema-automationstepid) or null | yes | The step it's on; null for the trigger. |
| `code` | string: one of `no_trigger`, `missing_tag`, `missing_email`, `missing_wait`, `missing_condition`, `missing_field`, `missing_value`, `missing_step`, `step_not_before`, `tracking_off`, `tag_deleted`, `field_deleted`, `email_deleted`, `form_deleted` | yes | `no_trigger`: no trigger yet. `missing_tag`, `missing_email`, `missing_wait`, `missing_condition`, `missing_field`, `missing_value`, `missing_step`: that setting isn't chosen yet. `step_not_before`: an `opened` or `clicked` condition names a step that isn't a send step earlier on the same path. `tracking_off`: it names a send step with tracking off. `tag_deleted`, `field_deleted`, `email_deleted`, `form_deleted`: the trigger or step names a tag, contact field, email or form that isn't one of the account's, usually because it was deleted (as a segment shows a deleted tag); choose another. |
| `message` | string | yes | What to fix, for a person. |

<a id="schema-automation"></a>

### Automation

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `status` | [AutomationStatus](#schema-automationstatus) | yes |  |
| `paused_reason` | string or null | yes | Why a paused automation is paused: `suspended` when the account's suspension paused it (it stays paused once the suspension is lifted, until it's resumed); null when its owner paused it, and when it isn't paused. |
| `draft` | [AutomationDefinition](#schema-automationdefinition) | yes |  |
| `draft_version` | integer | yes | Counts the draft's changes; a rename doesn't count. |
| `live` | [AutomationDefinition](#schema-automationdefinition) or null | yes | The published definition runs use; null until the automation is first turned on. |
| `live_version` | integer or null | yes | The live version's number; null until the automation is first turned on. |
| `has_unpublished_changes` | boolean | yes | The draft differs from the live version, so its changes reach runs only once published. False for a draft automation, which has no live version yet. |
| `send_steps` | array of [AutomationSendStep](#schema-automationsendstep) | yes | The live version's send steps, in path order, each with the email it sends as published and whether that email changed since (`email_changed_since_publish`). Empty until the automation is first turned on. |
| `problems` | array of [AutomationProblem](#schema-automationproblem) | yes | The draft's gaps, the trigger's first, then each step's in path order. Empty when it's complete. |
| `activated_at` | string (date-time) or null | yes | When it was first turned on; null until then. |
| `loop_stopped_at` | string (date-time) or null | yes | When this automation was last part of a loop between automations that was stopped: one automation's add or remove tag step set off another's trigger more than 3 deep (counting from the person, form or API change that started it), so nothing more was started. Set on the automation whose trigger the event matched and on the one whose step made it. Null when no loop was stopped since the automation was last published. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-automationlist"></a>

### AutomationList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AutomationListItem](#schema-automationlistitem) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-automationlistitem"></a>

### AutomationListItem

Type: [Automation](#schema-automation) and object

<a id="schema-automationsummary"></a>

### AutomationSummary

An automation's headline numbers on the list (MG-144), the same as
its report's (`getAutomationReport`); zeros for one with no runs.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `started_last_30_days` | integer | yes | Runs that started in the last 30 days (the report's `last_30_days.started`). |
| `completed` | integer | yes | Runs that went through every step, all time (the report's `all_time.completed`). |

<a id="schema-createautomationrequest"></a>

### CreateAutomationRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | Unique in the account, ignoring case; one line. |
| `trigger` | [AutomationTrigger](#schema-automationtrigger) or null |  | The trigger, or null (or left out) to choose it later. A tag trigger's `tag_id` and a signup trigger's `form_id` may be left out. |
| `reentry` | boolean |  | Whether a contact can go through it more than once. |

<a id="schema-updateautomationrequest"></a>

### UpdateAutomationRequest

Give at least one field.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  |  |
| `trigger` | [AutomationTrigger](#schema-automationtrigger) or null |  | The new trigger, or null to clear it. |
| `reentry` | boolean |  |  |

<a id="schema-automationsendstep"></a>

### AutomationSendStep

A send step of the live version and the email it sends, as published.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `step_id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `campaign_id` | string (uuid) | yes | The step's backing campaign, whose report has its numbers. |
| `email_id` | string (uuid) | yes |  |
| `email_version` | integer | yes | The email's version as published. |
| `email_changed_since_publish` | boolean | yes | The email was edited since it was published. What's sent is the email as published until the automation is published again. |

<a id="schema-confirmautomationrequest"></a>

### ConfirmAutomationRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `confirm` | string |  | The code from the summary, given only after the person said yes to it. Any case; the dash is optional. |

<a id="schema-automationpublished"></a>

### AutomationPublished

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `automation` | [Automation](#schema-automation) | yes |  |
| `published` | boolean | yes | Whether a version was published now. False for a resume with no changes, or one of an automation that was already active. |
| `version` | integer or null | yes | The version published now; null when none was. |
| `runs_ended` | integer | yes | Runs ended because their step isn't in the version published (`step_removed`). |

<a id="schema-testautomationrequest"></a>

### TestAutomationRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `to` | string (email) |  | Who gets every copy. Left out, the account owner. |

<a id="schema-automationtestresult"></a>

### AutomationTestResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `automation_id` | string (uuid) | yes |  |
| `to` | string | yes | Who every copy went to. |
| `sent` | integer | yes | Send steps whose email went, one copy each. |
| `skipped` | integer | yes | Send steps skipped for their problems. |
| `steps` | array of [AutomationTestStep](#schema-automationteststep) | yes | The draft's send steps in path order. |
| `sent_today` | integer | yes | Test emails the account sent in the last 24 hours, these included. |
| `daily_limit` | integer | yes | Test emails an account can send in any 24 hours. |

<a id="schema-automationteststep"></a>

### AutomationTestStep

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `step_id` | string | yes |  |
| `email_id` | string or null | yes | The step's email; null when it has none. |
| `name` | string | yes | The email's name; empty when the step has no email of the account's. |
| `subject` | string | yes | The email's subject, before `[Test] `; empty as for `name`. |
| `status` | string: one of `sent`, `skipped` | yes |  |
| `reason` | string or null | yes | Why a skipped step was skipped: the first of its `problems`' codes. Null for a sent step. |
| `from` | [MailAddress](#schema-mailaddress) or null | yes | Who the copy went from; null for a skipped step. |
| `problems` | array of object | yes | What stops the step's email being sent, each with its `code`, `message`, `hint` and any details (`url` for `unsafe_link`). The codes are the draft's problems on the step (`missing_email`, `email_deleted`), the email's launch problems (`missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `missing_subject`, `empty_email`, `invalid_html`, `merge_tag`), `check_failed` (an email check error) and `unsafe_link`, as activateAutomation lists them. Unlike there, an unsafe link here doesn't pause the account. Empty for a sent step. |

<a id="schema-automationrunstatus"></a>

### AutomationRunStatus

`active` is on its way through the steps; `completed` reached the
end of a path; `exited` ended early, and its `end_reason` says why.

Type: string: one of `active`, `completed`, `exited`

<a id="schema-automationendreason"></a>

### AutomationEndReason

Why a run ended early: its contact unsubscribed, bounced,
complained, was moved back to unconfirmed or was deleted; it was
taken out (`removed`, removeAutomationRun); the automation was
deleted; or a published version no longer had its step.
`waited_too_long` isn't used yet.

Type: string: one of `contact_unsubscribed`, `contact_bounced`, `contact_complained`, `contact_unconfirmed`, `contact_deleted`, `removed`, `automation_deleted`, `step_removed`, `waited_too_long`

<a id="schema-automationruncounts"></a>

### AutomationRunCounts

Runs counted by status; `active`, `completed` and `exited` add up to `started`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `started` | integer | yes |  |
| `active` | integer | yes | Still on their way through the steps. |
| `completed` | integer | yes | Reached the end of a path. |
| `exited` | integer | yes | Ended early. |
| `exited_by_reason` | object | yes | The exited runs by `end_reason`, every reason present. |

<a id="schema-automationstepreport"></a>

### AutomationStepReport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `step_id` | [AutomationStepId](#schema-automationstepid) | yes |  |
| `type` | string: one of `send_email`, `wait`, `add_tag`, `remove_tag`, `branch` | yes |  |
| `reached` | integer | yes | Runs that got to the step, over every version. |
| `here_now` | integer | yes | Active runs on the step now (waiting, or about to carry it out). |
| `yes` | integer or null | yes | An if/else's runs that went down its Yes path; null for any other step. |
| `no` | integer or null | yes | An if/else's runs that went down its No path; null for any other step. |
| `campaign_id` | string (uuid) or null | yes | A send step's backing campaign; null for any other step. |
| `report` | [CampaignReport](#schema-campaignreport) or null | yes | A send step's backing campaign's report; null for any other step. |

<a id="schema-automationreport"></a>

### AutomationReport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `automation_id` | string (uuid) | yes |  |
| `status` | [AutomationStatus](#schema-automationstatus) | yes |  |
| `live_version` | integer or null | yes | The live version, whose steps `steps` are; null until the automation is first turned on. |
| `all_time` | [AutomationRunCounts](#schema-automationruncounts) | yes |  |
| `last_30_days` | [AutomationRunCounts](#schema-automationruncounts) | yes |  |
| `steps` | array of [AutomationStepReport](#schema-automationstepreport) | yes | The live version's steps, in path order (each if/else followed by its Yes path, then its No path). |
| `as_of` | string (date-time) | yes |  |

<a id="schema-automationrun"></a>

### AutomationRun

One contact's way through an automation.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | yes |  |
| `automation_id` | string (uuid) | yes |  |
| `contact_id` | string (uuid) or null | yes | Null once the contact is deleted. |
| `email` | string or null | yes | The contact's address; null once it's deleted. |
| `status` | [AutomationRunStatus](#schema-automationrunstatus) | yes |  |
| `step_id` | [AutomationStepId](#schema-automationstepid) or null | yes | The step an active run is on, or an exited one stopped at; null for a completed run. |
| `started_at` | string (date-time) | yes |  |
| `ended_at` | string (date-time) or null | yes |  |
| `end_reason` | [AutomationEndReason](#schema-automationendreason) or null | yes | Why an exited run ended; null otherwise. |

<a id="schema-automationrunlist"></a>

### AutomationRunList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AutomationRun](#schema-automationrun) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-contactautomation"></a>

### ContactAutomation

An automation the contact is in, or was in lately, with its newest run there.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes | The automation's id. |
| `name` | string | yes |  |
| `run_id` | integer | yes |  |
| `status` | [AutomationRunStatus](#schema-automationrunstatus) | yes |  |
| `step_id` | [AutomationStepId](#schema-automationstepid) or null | yes | The step the run is on, or stopped at; null once it completed. |
| `started_at` | string (date-time) | yes |  |
| `ended_at` | string (date-time) or null | yes |  |
| `end_reason` | [AutomationEndReason](#schema-automationendreason) or null | yes |  |

<a id="schema-automationref"></a>

### AutomationRef

An automation, by id and name.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |

<a id="schema-automationpath"></a>

### AutomationPath

A path of the automation: `trigger` for the trigger's (top-level)
path, or an if/else's id and `:yes` or `:no` for one of its paths.

Type: string

<a id="schema-automationdefinitionexport"></a>

### AutomationDefinitionExport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `automation_id` | string (uuid) | yes |  |
| `draft_version` | integer | yes | The draft's version, to name when sending the definition back. |
| `definition` | [AutomationDefinition](#schema-automationdefinition) | yes |  |

<a id="schema-replaceautomationdefinitionrequest"></a>

### ReplaceAutomationDefinitionRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `draft_version` | integer | yes | The draft's version when you read it. |
| `definition` | object | yes | An AutomationDefinition. Steps may leave out `id` to get a new one, and settings not chosen yet may be left out or null. |

<a id="schema-addautomationsteprequest"></a>

### AddAutomationStepRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `draft_version` | integer | yes | The draft's version when you read it. |
| `step` | object | yes | An AutomationStep with at least its `type`, and no `id`. Settings not chosen yet may be left out or null. A new if/else may bring the steps of its `yes` and `no` paths. |
| `after` | [AutomationStepId](#schema-automationstepid) |  |  |
| `path` | [AutomationPath](#schema-automationpath) |  |  |

<a id="schema-updateautomationsteprequest"></a>

### UpdateAutomationStepRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `draft_version` | integer | yes | The draft's version when you read it. |
| `fields` | object | yes | The step's settings to set, by name, as the step shows them; null clears one. |

<a id="schema-moveautomationsteprequest"></a>

### MoveAutomationStepRequest

Give `after` or `path`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `draft_version` | integer | yes | The draft's version when you read it. |
| `after` | [AutomationStepId](#schema-automationstepid) |  |  |
| `path` | [AutomationPath](#schema-automationpath) |  |  |

<a id="schema-automationstepchange"></a>

### AutomationStepChange

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `step` | [AutomationStep](#schema-automationstep) | yes |  |
| `path` | [AutomationPath](#schema-automationpath) | yes |  |
| `index` | integer | yes | The step's place on its path, 0 for first. |
| `automation` | [Automation](#schema-automation) | yes |  |

<a id="schema-automationstepremoval"></a>

### AutomationStepRemoval

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `removed_step_ids` | array of [AutomationStepId](#schema-automationstepid) | yes | The step removed, then the steps that were on its paths if it was an if/else. |
| `automation` | [Automation](#schema-automation) | yes |  |

<a id="schema-importcolumns"></a>

### ImportColumns

The column each field comes from: its header, or its position as
`#3` (counting from 1) for a column whose header is blank or
repeated. Leave a field out to have it found from common headers, or
send an empty string to not import that field at all, even when a
column's header looks like it. Email can't be left empty.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string |  |  |
| `first_name` | string |  |  |
| `last_name` | string |  |  |
| `status` | string |  | A status column can only hold contacts back: `unsubscribed`, `bounced` and `complained` rows are added with that status, and `unconfirmed` rows stay unconfirmed. Other values are ignored. Found under the header `status`. |
| `tags` | string |  | A column of tag names separated by commas, put on each row's contact. Tags the account doesn't have are created; a file may name at most 200 different tags. Found under the header `tags`. |

<a id="schema-previewimportrequest"></a>

### PreviewImportRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `csv` | string | yes | The whole CSV file as UTF-8 text, header row first unless `has_header` is false. |
| `has_header` | [ImportHasHeader](#schema-importhasheader) |  |  |
| `columns` | [ImportColumns](#schema-importcolumns) |  |  |
| `field_columns` | [ImportFieldColumns](#schema-importfieldcolumns) |  |  |
| `new_fields` | [ImportNewFields](#schema-importnewfields) |  |  |

<a id="schema-importfieldcolumns"></a>

### ImportFieldColumns

The column each of the account's contact fields comes from, keyed by
the field's key or id: a header, or a position such as `#3`. An
empty string leaves the field out, even when a column's header
matches it. A field left out of this object fills from a column
whose header matches its name or key, compared loosely, if one isn't
already taken.

Type: object

<a id="schema-importnewfields"></a>

### ImportNewFields

Contact fields to make from columns, each filled from its column.
They're made when the import is created, all or none, within the
plan's field limit.

Type: array of [ImportNewField](#schema-importnewfield)

<a id="schema-importnewfield"></a>

### ImportNewField

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `column` | string | yes | The column, named as in `columns`. |
| `name` | string or null |  | The new field's name; its column's header when left out. Required for a column with no header. |

<a id="schema-importhasheader"></a>

### ImportHasHeader

False when the first row is a contact rather than a header, as when
contacts are pasted from a spreadsheet. Columns are then named by
position (`#1`, `#2` ...).

Type: boolean

<a id="schema-importpreview"></a>

### ImportPreview

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `separator` | string: one of `comma`, `semicolon`, `tab` | yes | The separator found in the first row. |
| `has_header_guess` | boolean | yes | Whether the first row looks like a header: false when it holds an email address in the column email would come from, or in any column when no header names one. It doesn't depend on the `has_header` sent, so it can be shown as a choice. |
| `rows` | integer | yes | Contact rows, not counting the header or blank rows. Counting stops past 100,000. |
| `columns` | array of [ImportPreviewColumn](#schema-importpreviewcolumn) | yes | The file's columns, in order. |
| `problem` | [ImportPreviewProblem](#schema-importpreviewproblem) or null | yes | Why `createImport` would refuse this file with these columns; null when it would take it. |

<a id="schema-importpreviewcolumn"></a>

### ImportPreviewColumn

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `position` | integer | yes | The column's place in the file, counting from 1. |
| `header` | string | yes | The column's header as written; empty when it has none, and always empty with `has_header` false. |
| `name` | string | yes | What to send in `columns` to pick this column. Its header, or `#3` for a column whose header is blank or repeated. |
| `field` | [ImportField](#schema-importfield) or null | yes | The built-in field this column would become; null when it isn't imported or fills a contact field. |
| `custom_field` | [ImportFieldRef](#schema-importfieldref) or null | yes | The account's contact field this column would fill: the one `field_columns` names, or one whose name or key matches the header. Null when none. |
| `new_field` | [ImportNewFieldPreview](#schema-importnewfieldpreview) or null | yes | The contact field the import would make from this column (`new_fields`); null when none. |
| `samples` | array of string | yes | The column's values in the first rows, an empty string where a row has none. |

<a id="schema-importfield"></a>

### ImportField

Type: string: one of `email`, `first_name`, `last_name`, `status`, `tags`

<a id="schema-importnewfieldpreview"></a>

### ImportNewFieldPreview

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `key` | string | yes | The key the new field would have. |

<a id="schema-importfieldref"></a>

### ImportFieldRef

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `key` | string | yes |  |
| `name` | string | yes |  |

<a id="schema-importpreviewproblem"></a>

### ImportPreviewProblem

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string | yes | The code `createImport` would refuse the file with, such as `no_email_column`, `invalid_mapping`, `too_many_rows`, `invalid_tag_name`, `too_many_tags`, `invalid_csv` (a quote that never closes), `no_rows` (a header with no contacts), `unknown_field`, `invalid_field_name`, `reserved_field_name`, `field_exists` or `field_limit`. |
| `message` | string | yes |  |

<a id="schema-createimportrequest"></a>

### CreateImportRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `csv` | string | yes | The whole CSV file as UTF-8 text, header row first unless `has_header` is false. |
| `has_header` | [ImportHasHeader](#schema-importhasheader) |  |  |
| `file_name` | string or null |  | The file's name, to tell imports apart later. Leave it out for pasted contacts. |
| `columns` | [ImportColumns](#schema-importcolumns) |  |  |
| `field_columns` | [ImportFieldColumns](#schema-importfieldcolumns) |  |  |
| `new_fields` | [ImportNewFields](#schema-importnewfields) |  |  |
| `tags` | array of string |  | Tags, by name or id, put on every contact the import adds. They must exist. |
| `permission_confirmed` | boolean |  | True says the account has these people's permission to mail them, so they're added `subscribed`. Otherwise they're `unconfirmed` and don't receive campaigns. |
| `list_source` | [ListSource](#schema-listsource) | yes |  |
| `list_source_detail` | string or null |  | Where the people came from, in a few words. Required when `list_source` is `other`. |

<a id="schema-listsource"></a>

### ListSource

Where an import's people came from. `form`: they signed up on my
site or form. `customers`: they bought from me. `personal`: people I
know personally. `export`: exported from another email tool.
`other`: described in `list_source_detail`.

Type: string: one of `form`, `customers`, `personal`, `export`, `other`

<a id="schema-importchecks"></a>

### ImportChecks

What the checks found in the file when the import was queued.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `invalid_rows` | integer | yes | Rows that aren't an email address, or couldn't be read. |
| `role_addresses` | integer | yes | Valid rows with a role address, such as info@, sales@ or admin@. |
| `disposable_addresses` | integer | yes | Valid rows with an address at a disposable (throwaway) mail domain. |

<a id="schema-importfieldcolumn"></a>

### ImportFieldColumn

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `field` | [ImportFieldRef](#schema-importfieldref) | yes |  |
| `column` | string | yes | The column the field comes from, named as in `columns`. |
| `created` | boolean | yes | The import made this field. |

<a id="schema-importstatus"></a>

### ImportStatus

`waiting`: a Mailchimp import whose subscribed contacts would take
the account past its contact limit. Its unsubscribed and bounced
contacts are in; the rest follow by themselves once the account is on
the paid plan, and `waiting_note` says when that won't happen.
`cancelled`: a waiting import cancelled with `cancelImport`.

Type: string: one of `queued`, `running`, `waiting`, `done`, `failed`, `cancelled`

<a id="schema-skipreason"></a>

### SkipReason

`not_subscribed` and `archived` are Mailchimp imports' only: a
non-subscribed (transactional) or archived member.
`invalid_email`: not an email address. `invalid_row`: the row
couldn't be read as CSV (a stray quote, say). `duplicate`: the same
address is on an earlier row. `exists`: the account already has the
contact, which isn't added again; only its contact fields take the
row's non-blank values. `suppressed`: the address
unsubscribed, bounced or complained before. `over_limit`: a free
account, or a tester account (MG-86), was full.

Type: string: one of `invalid_email`, `invalid_row`, `duplicate`, `exists`, `suppressed`, `over_limit`, `not_subscribed`, `archived`

<a id="schema-import"></a>

### Import

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `kind` | string: one of `csv`, `mailchimp` | yes | A CSV file (`createImport`) or a Mailchimp export (`confirmMailchimpBundle`). |
| `file_name` | string or null | yes | The file's name; null for contacts pasted in rather than uploaded as a file. |
| `status` | [ImportStatus](#schema-importstatus) | yes |  |
| `contact_status` | string: one of `subscribed`, `unconfirmed` | yes | The status added contacts get; `subscribed` only when permission was confirmed. |
| `columns` | object | yes | The header of the column each field came from; null when the file has none. |
| `tags` | array of [TagRef](#schema-tagref) | yes | Tags put on the added contacts. A tag deleted since is left out. |
| `total_rows` | integer | yes | Contact rows in the file, not counting the header and blank rows. |
| `processed_rows` | integer | yes |  |
| `imported` | integer | yes | Contacts added. |
| `skipped` | integer | yes |  |
| `skipped_by_reason` | object | yes |  |
| `existing_tagged` | integer | yes | A Mailchimp import's addresses that were already contacts and only gained tags; 0 for a CSV. |
| `existing_suppressed` | integer | yes | Of those, how many Mailchimp's unsubscribe or clean took off the mailing list. |
| `existing_updated` | integer | yes | Contacts already in the account whose contact fields the import changed. They're counted in `skipped_by_reason.exists` too, since the import didn't add them. |
| `field_columns` | array of [ImportFieldColumn](#schema-importfieldcolumn) | yes | The contact fields the import fills and the column each comes from, in the fields' order. A field deleted since is left out, and its column isn't imported. |
| `review` | string: one of `none`, `held`, `approved` | yes | A `held` import's contacts aren't mailed until mailgoose approves it. |
| `hold_reason` | string or null | yes | Why a held import is held: `shared_list` (many of its addresses are on other accounts' lists), `risky_addresses` (many role or disposable addresses), `invalid_addresses` (many rows that aren't addresses), `large_first_import` or `over_contact_limit`. |
| `hold_message` | string or null | yes | Why the import is held, in plain words, for showing to the account; null when it isn't held. |
| `list_source` | null or [ListSource](#schema-listsource) | yes | Where the account said the people came from; null for imports made before it was asked. |
| `list_source_detail` | string or null | yes |  |
| `checks` | [ImportChecks](#schema-importchecks) | yes |  |
| `mailchimp` | null or object | yes | For a Mailchimp import, the upload it came from and how far its emails have got; null for a CSV. |
| `waiting_note` | string or null | yes | For a `waiting` import, what it waits for. A tester account's wait never ends, and deleting contacts doesn't restart one, so the note says to cancel it (`cancelImport`). Null otherwise. |
| `error` | string or null | yes | Why a `failed` import stopped. |
| `created_at` | string (date-time) | yes |  |
| `started_at` | string (date-time) or null | yes |  |
| `finished_at` | string (date-time) or null | yes |  |

<a id="schema-createmailchimpbundlerequest"></a>

### CreateMailchimpBundleRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `file` | string (binary) | yes | The export, as Mailchimp gave it, at most 25 MB. |
| `audience_name` | string |  | The audience's name when the export doesn't say (an audience export or a CSV). Default "Mailchimp". |
| `group_columns` | array of string |  | Member-file columns that are Mailchimp groups; each group becomes a tag `Category: Group`. |

<a id="schema-confirmmailchimpbundlerequest"></a>

### ConfirmMailchimpBundleRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `permission_confirmed` | boolean | yes | True says these people agreed to get your email. Required. |
| `campaigns` | integer |  | How many of the newest campaigns become HTML emails. |
| `idempotency_key` | string |  | Confirming the same export again with this key returns the import already made. |
| `form_tags` | array of string |  | Group tags (from the preview's `audiences[].groups`) that each audience's new signup form puts on everyone who signs up with it, besides its `audience: <name>` tag when the export has more than one audience. A tag goes on the form of every audience that has that group. None by default. |
| `field_columns` | [ImportFieldColumns](#schema-importfieldcolumns) |  | The merge field each of the account's contact fields comes from, keyed by the field's key or id: a merge field's name as the preview's `merge_fields[].name` has it. An empty string leaves the field out. A field left out of this object takes a merge field whose name matches its name or key, compared loosely, if one isn't taken. Works past the field limit. |
| `new_fields` | [ImportNewFields](#schema-importnewfields) |  | Contact fields to make, each from the merge field `column` names (as `merge_fields[].name`), named after it unless `name` is given. Left out, the import makes the preview's defaults: one for each merge field not matched, in Mailchimp's order, within the plan's field limit. An empty list makes none. |

<a id="schema-mailchimpconnect"></a>

### MailchimpConnect

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `authorize_url` | string (uri) | yes | Mailchimp's page to open, in a browser signed in to this mailgoose account. |
| `expires_at` | string (date-time) | yes | When the link stops working. |

<a id="schema-mailchimpconnection"></a>

### MailchimpConnection

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `connected` | boolean | yes |  |
| `can_connect` | boolean | yes | Whether connecting a Mailchimp account is set up here. When false, `connectMailchimp` answers `mailchimp_not_configured`; upload the export instead. |
| `account_name` | string or null | yes | The Mailchimp account's name, as Mailchimp gives it. |
| `data_center` | string or null | yes | The Mailchimp data center the account is on, such as us21. |
| `connected_at` | string (date-time) or null | yes |  |
| `expires_at` | string (date-time) or null | yes | When mailgoose forgets the access, if the import hasn't already. |

<a id="schema-mailchimpaudiencelist"></a>

### MailchimpAudienceList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `audiences` | array of [MailchimpAccountAudience](#schema-mailchimpaccountaudience) | yes |  |

<a id="schema-mailchimpaccountaudience"></a>

### MailchimpAccountAudience

An audience of the connected Mailchimp account, with Mailchimp's own counts.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | yes | Mailchimp's id for the audience (its list id). |
| `name` | string | yes |  |
| `double_optin` | boolean | yes | Whether the audience asks new subscribers to confirm. |
| `members` | object | yes |  |

<a id="schema-createmailchimpfetchrequest"></a>

### CreateMailchimpFetchRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `audience_ids` | array of string | yes | Audience ids from `listMailchimpAudiences`. |
| `segment_ids` | array of string |  | Saved segments of those audiences, by Mailchimp's segment id. Each becomes a tag `segment: <name>` on the members it has now. |
| `campaigns` | integer |  | How many of the newest sent campaigns to read. |

<a id="schema-mailchimpfetch"></a>

### MailchimpFetch

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `status` | string: one of `queued`, `running`, `done`, `failed` | yes |  |
| `step` | string | yes | What it's reading while running: `audiences`, `segments`, `members` or `campaigns`; empty otherwise. |
| `audience` | string or null | yes | The audience being read during `members`. |
| `members_read` | integer | yes |  |
| `members_total` | integer | yes | The members the audiences had when the fetch started. |
| `audience_ids` | array of string | yes |  |
| `segment_ids` | array of string | yes |  |
| `campaigns` | integer | yes |  |
| `error` | null or object | yes | Why it failed; null unless `failed`. |
| `bundle_id` | string (uuid) or null | yes |  |
| `bundle` | null or [MailchimpBundle](#schema-mailchimpbundle) | yes | The fetched bundle once `done`, as `getMailchimpBundle` shows it. |
| `created_at` | string (date-time) | yes |  |
| `finished_at` | string (date-time) or null | yes |  |

<a id="schema-mailchimpbundle"></a>

### MailchimpBundle

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `file_name` | string or null | yes |  |
| `bytes` | integer | yes | The uploaded file's size. |
| `status` | string: one of `unconfirmed`, `confirmed` | yes |  |
| `created_at` | string (date-time) | yes |  |
| `expires_at` | string (date-time) | yes | When an unconfirmed upload is deleted. |
| `confirmed_at` | string (date-time) or null | yes |  |
| `import_id` | string (uuid) or null | yes | The contacts import, once confirmed; null when the export had no contacts. |
| `campaigns` | integer | yes | How many of the newest campaigns become emails. |
| `preview` | null or [MailchimpPreview](#schema-mailchimppreview) | yes | What importing would do; null once the file has been used and removed. |
| `emails` | [MailchimpEmailProgress](#schema-mailchimpemailprogress) | yes |  |
| `forms` | array of [MailchimpBundleForm](#schema-mailchimpbundleform) | yes | Once confirmed, each audience's signup form, which replaces its Mailchimp embedded form: email, first name and last name, double opt-in on. A new one is a draft, taking no signups until it's saved (`updateForm`, or opening and saving it in the web app); an audience an earlier import already made a form for keeps that one (`new` false). Empty before confirming. |

<a id="schema-mailchimppreview"></a>

### MailchimpPreview

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `source` | string: one of `account_export`, `audience_export`, `audience_csv`, `connected_account` | yes | `connected_account`: fetched from a connected Mailchimp account (`createMailchimpFetch`). |
| `audiences` | array of [MailchimpAudience](#schema-mailchimpaudience) | yes |  |
| `contacts` | null or [MailchimpContactsPreview](#schema-mailchimpcontactspreview) | yes | What importing the contacts would do; null when the export has none. |
| `emails` | array of [MailchimpEmail](#schema-mailchimpemail) | yes | The emails confirming with the default `campaigns` would make, templates first, then campaigns newest first. |
| `campaigns_available` | integer | yes | Campaigns in the export with HTML, of which `campaigns` come over. |
| `ignored_files` | array of object | yes |  |
| `segment_tags` | array of object |  | For a fetched bundle, the tags made from Mailchimp saved segments: a snapshot of each segment's members when fetched, which doesn't update. |
| `templates_not_fetched` | integer |  | For a fetched bundle, the account's own templates. Mailchimp's API doesn't give their HTML; upload the account export to bring them over. |

<a id="schema-mailchimpbundleform"></a>

### MailchimpBundleForm

A signup form an import made, or found from an earlier one, for an audience.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `audience` | string | yes | The Mailchimp audience it was made for. |
| `new` | boolean | yes | False when an earlier import had already made it. |

<a id="schema-mailchimpaudience"></a>

### MailchimpAudience

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `members` | integer | yes |  |
| `by_status` | [MailchimpStatusCounts](#schema-mailchimpstatuscounts) | yes |  |
| `groups` | array of string | yes | The tags its members' Mailchimp groups become, `Category: Name`, sorted. Confirming with some of them in `form_tags` puts them on the audience's new signup form. |
| `double_optin` | boolean |  | Only for a bundle fetched from a connected account: whether Mailchimp asked this audience's signups to confirm. The signup form mailgoose makes for it has double opt-in on either way. |

<a id="schema-mailchimpstatuscounts"></a>

### MailchimpStatusCounts

Member rows by their Mailchimp status.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subscribed` | integer | yes |  |
| `unsubscribed` | integer | yes |  |
| `cleaned` | integer | yes |  |
| `pending` | integer | yes |  |
| `transactional` | integer | yes |  |
| `archived` | integer | yes |  |

<a id="schema-mailchimpcontactspreview"></a>

### MailchimpContactsPreview

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `new` | object | yes | Addresses that would become new contacts, by the status they'd have. |
| `existing_tagged` | integer | yes | Addresses already contacts here, which would only gain tags and the values of the merge fields brought over. |
| `existing_suppressed` | integer | yes | Of those, how many Mailchimp's unsubscribe or clean would take off the mailing list. |
| `skipped` | object | yes |  |
| `tags_to_create` | array of string | yes |  |
| `merge_suppressed` | integer | yes | Addresses subscribed in one audience but unsubscribed or cleaned in another, so suppressed. |
| `merge_suppressed_examples` | array of string | yes | Up to 100 of them. |
| `dropped_fields` | array of string | yes | Columns that aren't imported: Mailchimp's own, such as MEMBER_RATING or LAST_CHANGED, and merge fields past the 100 an audience's values are read for. |
| `merge_fields` | array of [MailchimpMergeField](#schema-mailchimpmergefield) | yes | The merge fields beyond first and last name, in Mailchimp's order, each with what it would become by default: the contact field it fills, the field the import would make, or neither. Merge fields of several audiences with the same name are one. |
| `fields` | object | yes | The plan's contact field limit, and what the default choices use of it. |
| `renamed_tags` | array of object | yes |  |
| `names_cut` | integer | yes | Members with a tags, group or permission cell too long to read whole. |
| `with_optin_time` | integer | yes | Subscribed addresses with a Mailchimp opt-in time. |
| `newest_optin` | string (date-time) or null | yes |  |
| `plan` | object | yes | The plan the account would need after the import, and its price. |
| `holds` | array of string | yes | Why the import would be held for review, as `hold_reason` codes, the first being the one recorded. |
| `waits` | boolean | yes | True when the subscribed contacts would take the account past its limit, so they wait until the plan covers them. |

<a id="schema-mailchimpmergefield"></a>

### MailchimpMergeField

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | The merge field's name, as `field_columns` and `new_fields` name it. |
| `tags` | array of string | yes | Its Mailchimp merge tags, such as `MMERGE3`, where the export says: a connected account's does, an uploaded export doesn't, so this is empty for an upload. The emails' merge tags are matched to merge fields by these, else by name. |
| `audiences` | array of string | yes | The audiences that have it. |
| `members` | integer | yes | Member rows with a value for it. |
| `samples` | array of string | yes | Up to 3 of its values. |
| `custom_field` | [ImportFieldRef](#schema-importfieldref) or null | yes | The account's contact field it would fill, matched by name or key; null when none. |
| `new_field` | [ImportNewFieldPreview](#schema-importnewfieldpreview) or null | yes | The contact field the import would make from it; null when none. |
| `skip_reason` | string: one of `field_limit`, `invalid_field_name`, `reserved_field_name`, `field_exists` or null | yes | Why it's left out by default: `field_limit` when the plan's field limit has no room for another field, or the code a field of its name would be refused with (`invalid_field_name`, `reserved_field_name`, `field_exists`); it can still go into an existing field, or a new field of another name. Null when it fills a field. |

<a id="schema-mailchimpemail"></a>

### MailchimpEmail

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `from` | string: one of `template`, `campaign` | yes |  |
| `file` | string | yes | The export file it came from. |
| `name` | string | yes |  |
| `subject` | string | yes |  |
| `preview_text` | string | yes |  |
| `images` | integer | yes | Mailchimp-hosted images copied into mailgoose. |
| `merge_tags` | array of [MailchimpEmailMergeTag](#schema-mailchimpemailmergetag) | yes | The Mailchimp merge tags it uses beyond the ones mailgoose always converts (names, email, unsubscribe, subject, preview text and the postal address) and conditionals, each once, with what each became: a contact field's tag, or taken out (with a `mailchimp_tag_removed` warning). In a preview, as the merge fields' default choices would make them; once made, as they were made. Empty for an email made before this was listed. |
| `errors` | array of [MailchimpEmailNote](#schema-mailchimpemailnote) | yes | What stops it being sent until it's fixed; the email is made anyway. |
| `warnings` | array of [MailchimpEmailNote](#schema-mailchimpemailnote) | yes |  |
| `email_id` | string (uuid) or null | yes | The email made; null in a preview. |

<a id="schema-mailchimpemailmergetag"></a>

### MailchimpEmailMergeTag

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `tag` | string | yes | The tag as Mailchimp writes it. |
| `merge_field` | string or null | yes | The import's merge field the tag is, by name, matched by its Mailchimp tag or else by name; null when none. |
| `field` | [MailchimpTagField](#schema-mailchimptagfield) or null | yes | The contact field whose tag, `{{key}}`, took its place, with no fallback; null when it was taken out because no contact field matches it or its merge field is left out. |
| `new_field` | boolean | yes | True when `field` is one the import makes. |

<a id="schema-mailchimptagfield"></a>

### MailchimpTagField

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `key` | string | yes | The field's key; its merge tag is `{{key}}`. |
| `name` | string | yes |  |

<a id="schema-mailchimpemailnote"></a>

### MailchimpEmailNote

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string: one of `mailchimp_tag_removed`, `mailchimp_conditional`, `mailchimp_tracking_link`, `image_not_copied`, `invalid_html`, `html_warning`, `too_large` | yes |  |
| `message` | string | yes |  |
| `line` | integer |  |  |

<a id="schema-mailchimpemailprogress"></a>

### MailchimpEmailProgress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `status` | string: one of `none`, `queued`, `running`, `done`, `failed` | yes | `none` until confirmed. |
| `total` | integer | yes |  |
| `made` | array of [MailchimpEmail](#schema-mailchimpemail) | yes |  |
| `error` | string or null | yes |  |

<a id="schema-importlist"></a>

### ImportList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Import](#schema-import) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-skippedrow"></a>

### SkippedRow

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `row` | integer | yes | The row's line in the file, where the header is 1. |
| `source` | string or null | yes | For a Mailchimp import, the export file and row it came from, as `file:row`; null for a CSV. |
| `email` | string | yes | The email cell as written; empty when the row couldn't be read. |
| `reason` | [SkipReason](#schema-skipreason) | yes |  |

<a id="schema-skippedrowlist"></a>

### SkippedRowList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [SkippedRow](#schema-skippedrow) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createdomainrequest"></a>

### CreateDomainRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | The domain to send from, such as `example.com` or `news.example.com`. Internationalized names are stored in their ASCII (punycode) form. |

<a id="schema-domainstatus"></a>

### DomainStatus

`pending` until every required record is found and Amazon SES has
verified the domain; `verified` after that; `failed` when 72 hours of
checks passed without it.

Type: string: one of `pending`, `verified`, `failed`

<a id="schema-dnsrecord"></a>

### DnsRecord

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `purpose` | string: one of `dkim`, `mail_from_mx`, `mail_from_spf`, `dmarc` | yes |  |
| `type` | string: one of `CNAME`, `MX`, `TXT` | yes |  |
| `name` | string | yes | The full record name, such as `abc._domainkey.example.com`. |
| `value` | string | yes |  |
| `priority` | integer or null | yes | The MX priority; null for other types. |
| `required` | boolean | yes | Whether the domain needs this record to verify. The DMARC record is only suggested. |
| `status` | string: one of `found`, `missing`, `wrong`, `unchecked` | yes | What the last check found; `unchecked` before the first check. |
| `found` | array of string | yes | The values the lookup returned, when there were any. |
| `detail` | string or null | yes | What is wrong, or why the lookup failed. |

<a id="schema-domain"></a>

### Domain

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `status` | [DomainStatus](#schema-domainstatus) | yes |  |
| `mail_from_domain` | string | yes | The MAIL FROM subdomain, where bounces go. |
| `records` | array of [DnsRecord](#schema-dnsrecord) | yes |  |
| `ses_status` | string or null | yes | Amazon SES's DKIM verification status at the last check: `pending`, `success`, `failed`, `temporary_failure`, `not_started`, or `not_found` and `unknown` when SES couldn't say. Null before the first check. |
| `created_at` | string (date-time) | yes |  |
| `last_checked_at` | string (date-time) or null | yes |  |
| `check_until` | string (date-time) | yes | When background checks of a pending domain stop. |
| `verified_at` | string (date-time) or null | yes |  |
| `failed_at` | string (date-time) or null | yes |  |
| `records_changed` | boolean |  | Only in `verifyDomain` responses. True when the domain was set up again with new DKIM records, which replace the old ones in DNS. |

<a id="schema-domainlist"></a>

### DomainList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Domain](#schema-domain) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createapikeyrequest"></a>

### CreateApiKeyRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `scope` | [ApiKeyScope](#schema-apikeyscope) | yes |  |

<a id="schema-accountsettings"></a>

### AccountSettings

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `plan` | string: one of `free`, `paid` | yes |  |
| `from_name` | string or null | yes | The default From name for new campaigns. |
| `from_email` | string or null | yes | The default From address for new campaigns. |
| `postal_address` | string or null | yes | The mailing address in every email's footer, one line per `\n`. |
| `time_zone` | string | yes | An IANA time zone name. |
| `missing_for_send` | array of string | yes | Settings a campaign can't launch without, such as `postal_address`. Empty when none are missing. |
| `send_limit` | [SendLimit](#schema-sendlimit) | yes |  |
| `terms` | [TermsStatus](#schema-termsstatus) | yes |  |
| `sending_mode` | [SendingMode](#schema-sendingmode) | yes |  |
| `tester` | [TesterStatus](#schema-testerstatus) or null | yes | The account's tester state when it's a tester account (MG-86); null otherwise. |
| `sending_slug` | string | yes | The account's name on mailgoose's shared sending domain (MG-85), made from the account's name when it was created. It doesn't change when the account is renamed. |
| `shared_address` | string or null | yes | Where the account's email goes from when its From isn't on a verified domain of its own (MG-85): `sending_slug` at mailgoose's shared sending domain, with replies to the From address, which has to be the owner's own sign-in address or a confirmed sender address (`listSenderAddresses`). Null when the server has shared sending off, and every From needs a verified domain. A custom domain is optional, but better for deliverability and trust. |
| `default_from_email` | string or null | yes | The address an email goes as when neither it nor the account sets a From (MG-108): the owner's own sign-in address, when the server has shared sending on and the account has no verified domain of its own. Such an email goes from `shared_address`, under the account's name, with replies to this address. Null when shared sending is off or the account has a verified domain, where a missing From is refused (`missing_from`). Worked out when read, not stored: `from_email` stays null. |
| `created_at` | string (date-time) | yes |  |

<a id="schema-testerstatus"></a>

### TesterStatus

A tester account (MG-86) is one of the people invited to try
mailgoose before launch. It sends real campaigns within tight
limits: `credits` sends for its life (campaign copies and test sends
alike; SES mailbox simulator addresses, `*@simulator.amazonses.com`,
use none), 100 campaign copies a day, 500 contacts and a stricter
automatic pause. A launch or test send that needs more than `left`,
or comes after `until`, is refused with the code `tester_limit` and
nothing is sent.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `started_at` | string (date-time) | yes | When it became a tester; credits are counted from then. |
| `until` | string (date-time) | yes | When it stops sending. |
| `credits` | integer | yes |  |
| `used` | integer | yes | Campaign copies queued, sending or sent, and test sends, since `started_at`, leaving out simulator addresses. |
| `left` | integer | yes |  |
| `ended` | boolean | yes | Whether `until` has passed. |

<a id="schema-sendingmode"></a>

### SendingMode

`test` while the account is in test mode (MG-80): it sends only to
its confirmed test addresses (`listTestAddresses`) and its owner's
own sign-in address. Launches and test sends to anyone else are
refused with the code `test_mode`, and its forms take signups only
from those addresses. mailgoose staff allow `full` sending.

Type: string: one of `test`, `full`

<a id="schema-testaddress"></a>

### TestAddress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `email` | string | yes |  |
| `status` | string: one of `pending`, `confirmed` | yes | `pending` until the emailed link is used; only `confirmed` addresses can be sent to in test mode. |
| `confirm_sent_at` | string (date-time) or null | yes | When the latest confirm link was emailed; null once confirmed, or when the email couldn't be sent. |
| `confirm_expires_at` | string (date-time) or null | yes | When the latest confirm link stops working; null once confirmed. |
| `confirmed_at` | string (date-time) or null | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-testaddresslist"></a>

### TestAddressList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [TestAddress](#schema-testaddress) | yes |  |
| `next_cursor` | null | yes |  |

<a id="schema-addtestaddressrequest"></a>

### AddTestAddressRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | yes |  |

<a id="schema-confirmtestaddressrequest"></a>

### ConfirmTestAddressRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `token` | string | yes | The `token` in the confirm link's query. |

<a id="schema-confirmedtestaddress"></a>

### ConfirmedTestAddress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | yes |  |
| `account_name` | string | yes | The account the address now gets test mode's emails from. |
| `confirmed_at` | string (date-time) | yes |  |

<a id="schema-senderaddress"></a>

### SenderAddress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `email` | string | yes |  |
| `status` | string: one of `pending`, `confirmed` | yes | `pending` until the emailed link is used; only a `confirmed` address can send from the shared domain. |
| `confirm_sent_at` | string (date-time) or null | yes | When the latest confirm link was emailed; null once confirmed, or when the email couldn't be sent. |
| `confirm_expires_at` | string (date-time) or null | yes | When the latest confirm link stops working; null once confirmed. |
| `confirmed_at` | string (date-time) or null | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-senderaddresslist"></a>

### SenderAddressList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [SenderAddress](#schema-senderaddress) | yes |  |
| `next_cursor` | null | yes |  |

<a id="schema-addsenderaddressrequest"></a>

### AddSenderAddressRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | yes |  |

<a id="schema-confirmsenderaddressrequest"></a>

### ConfirmSenderAddressRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `token` | string | yes | The `token` in the confirm link's query. |

<a id="schema-confirmedsenderaddress"></a>

### ConfirmedSenderAddress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string | yes |  |
| `account_name` | string | yes | The account that may now send with this address as its sender. |
| `confirmed_at` | string (date-time) | yes |  |

<a id="schema-sendlimit"></a>

### SendLimit

How many campaign recipients the account may send to in 24 hours.
New accounts start low and double each week of clean sending up to
the usual limit. A campaign whose spam complaints or hard bounces
pass the early-warning limits (0.05% and 2% by default) lowers it to
the new-account limit for 7 days. Where the server has a shared
sending domain, an account with no verified domain of its own stays
at the new-account limit (`needs_domain`), and one that verifies a
domain grows from when it did.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `daily` | integer | yes |  |
| `usual` | integer | yes | The limit for an established account in good standing. |
| `reason` | string or null | yes | Why `daily` is under `usual` (or set by mailgoose); null at the usual limit. |
| `lowered_until` | string (date-time) or null | yes | When a lowered limit lifts; null when it isn't lowered. |
| `needs_domain` | boolean | yes | True when `daily` is held at the new-account limit because the account has no verified domain of its own and sends from the shared sending domain: adding a domain (`createDomain`) is how it sends more. |

<a id="schema-termsstatus"></a>

### TermsStatus

Which version of mailgoose's terms the account accepted, and the
version in force now. Versions are dates, `YYYY-MM-DD`; what changed
in each is on the web app's `/policies/changes` page.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `accepted_version` | string or null | yes | The latest version the account accepted; null if it never accepted one. |
| `accepted_at` | string (date-time) or null | yes | When it accepted that version. |
| `current_version` | string | yes | The version in force now. |
| `current_effective` | string (date) | yes | The day the current version took effect. |
| `acceptance_needed` | boolean | yes | True when the account hasn't accepted the current version. Campaigns can't launch until it does; accept with `acceptTerms`. |

<a id="schema-accepttermsrequest"></a>

### AcceptTermsRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | string | yes | The version being accepted. It must be the current one. |

<a id="schema-updateaccountrequest"></a>

### UpdateAccountRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  | A new name is checked as at sign-up (`account_name` in `createSignup`): one that could pass for someone else on the shared sending domain is a 422 `account_name_not_allowed`. The current name, sent back unchanged, is never refused. |
| `from_name` | string or null |  | One line, without quotes or angle brackets. `null` removes it. It's used only for email from a domain verified for the account; email from the shared sending domain goes under the account's name. |
| `from_email` | string (email) or null |  | `null` removes it. |
| `postal_address` | string or null |  | Up to 8 lines separated by `\n`; blank lines are dropped. `null` removes it. |
| `time_zone` | string |  | An IANA time zone name, such as `America/New_York` or `UTC`. |

<a id="schema-apikeyscope"></a>

### ApiKeyScope

`full` can do everything. `draft` can do everything except launch
campaigns, change billing and manage keys.

Type: string: one of `full`, `draft`

<a id="schema-apikey"></a>

### ApiKey

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `scope` | [ApiKeyScope](#schema-apikeyscope) | yes |  |
| `hint` | string | yes | The secret's prefix and last four characters, to tell keys apart. |
| `created_at` | string (date-time) | yes |  |
| `last_used_at` | string (date-time) or null | yes | When the key last made a request, to the minute; null if never. |

<a id="schema-createdapikey"></a>

### CreatedApiKey

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `key` | [ApiKey](#schema-apikey) | yes |  |
| `secret` | string | yes | The key itself. It's shown only in this response. |

<a id="schema-apikeylist"></a>

### ApiKeyList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [ApiKey](#schema-apikey) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-plancheckoutrequest"></a>

### PlanCheckoutRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `interval` | string: one of `month`, `year` | yes | Bill each month ($5 a unit) or each year ($50 a unit). |

<a id="schema-plancheckout"></a>

### PlanCheckout

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `url` | string (uri) | yes | Stripe's Checkout page; open it in a browser to pay. |
| `interval` | string: one of `month`, `year` | yes |  |
| `units` | integer | yes | Plan units the subscription starts with, from the account's contacts now. |
| `unit_price_cents` | integer | yes | One unit's price each interval, before any sales tax, in cents. |
| `currency` | string: one of `usd` | yes |  |
| `expires_at` | string (date-time) | yes | When the page stops working. |

<a id="schema-planportal"></a>

### PlanPortal

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `url` | string (uri) | yes | Stripe's customer portal page; open it in a browser. |

<a id="schema-plan"></a>

### Plan

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `plan` | string: one of `free`, `paid` | yes |  |
| `status` | string or null | yes | Stripe's subscription status: `active`, `past_due` or `unpaid` (a renewal failed; sending is paused while Stripe retries the card), `canceled`, and so on. Null for an account that never subscribed. |
| `interval` | string or null | yes | `month` or `year`; null without a subscription. |
| `units` | integer | yes | Plan units the subscription is billed for; 0 without one. |
| `current_period_end` | string (date-time) or null | yes | When the paid period ends and the subscription renews, or ends if it's cancelled. |
| `cancel_at_period_end` | boolean | yes | True when the plan was cancelled and ends at `current_period_end`. |
| `contacts` | integer | yes | Counted contacts now (subscribed and unconfirmed). |
| `units_needed` | integer | yes | The plan units those contacts make. |
| `prices` | object | yes |  |
| `included_contacts` | integer | yes | The counted contacts the first unit covers (2,500). |
| `contacts_per_unit` | integer | yes | The counted contacts each further unit covers (10,000). |
| `free_plan` | object | yes | The free plan's limits. |
| `paid_sending` | object | yes | A paid account's daily sending limit. It starts at `starting_daily` and doubles each week of clean sending up to `most_daily`. With `needs_domain` true, this account sends from mailgoose's shared domain and stays at `starting_daily` until it verifies a domain of its own. |
| `credit_packs` | object | yes | Credit packs, which the paid plan can buy. |
| `contact_field_limit` | integer | yes | The most contact fields (`listContactFields`) this account's plan allows: 20 on every plan today. |
| `automation_limit` | integer | yes | The most automations (`listAutomations`), in any state, this account's plan allows: 20 on every plan today. |

<a id="schema-creditcheckoutrequest"></a>

### CreditCheckoutRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `pack` | string | yes | The pack's name, such as `10k`; case doesn't matter. |

<a id="schema-creditcheckout"></a>

### CreditCheckout

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `url` | string (uri) | yes | Stripe's Checkout page; open it in a browser to pay. |
| `pack` | string | yes |  |
| `credits` | integer | yes |  |
| `price_cents` | integer | yes | The pack's price before any sales tax, in cents. |
| `currency` | string: one of `usd` | yes |  |
| `expires_at` | string (date-time) | yes | When the page stops working. |

<a id="schema-creditsummary"></a>

### CreditSummary

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `balance` | integer | yes | Credits available now, not counting any reserved for a send in progress. |
| `plan` | string: one of `free`, `paid` | yes |  |
| `next_grant_at` | string (date-time) or null | yes | When the next free monthly credits arrive, on the free or the paid plan; null while the account is pending. |

<a id="schema-credittransactiontype"></a>

### CreditTransactionType

`grant` is a free monthly grant and `purchase` a bought credit pack.
`reserve` holds credits for a send and `release` gives back what it
didn't use. `spend` is credits used directly and `expiry` credits
that ran out. `fee` isn't used: the paid plan is billed to a card.

Type: string: one of `grant`, `purchase`, `reserve`, `release`, `spend`, `fee`, `expiry`

<a id="schema-credittransaction"></a>

### CreditTransaction

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string | yes |  |
| `type` | [CreditTransactionType](#schema-credittransactiontype) | yes |  |
| `amount` | integer | yes | Credits added (positive) or taken (negative). |
| `expires_at` | string (date-time) or null | yes | When a grant's or purchase's credits expire; null for other types. |
| `ref` | string | yes | What the transaction is for, such as a campaign id; empty when there's nothing to point to. |
| `created_at` | string (date-time) | yes |  |

<a id="schema-credittransactionlist"></a>

### CreditTransactionList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [CreditTransaction](#schema-credittransaction) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createdeviceloginrequest"></a>

### CreateDeviceLoginRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `client_name` | string |  | Where the login comes from, such as the computer's name; shown on the approval page and used as the token's name. |

<a id="schema-deviceloginstart"></a>

### DeviceLoginStart

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `device_code` | string | yes | The CLI's secret for polling. Don't show it. |
| `user_code` | string | yes | The code the person confirms in the browser. |
| `verification_url` | string (uri) | yes | Where the person approves the code. |
| `verification_url_complete` | string (uri) | yes | `verification_url` with the code filled in. |
| `expires_in` | integer | yes | Seconds until the request expires. |
| `interval` | integer | yes | Seconds to wait between polls. |

<a id="schema-polldeviceloginrequest"></a>

### PollDeviceLoginRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `device_code` | string | yes |  |

<a id="schema-deviceloginpending"></a>

### DeviceLoginPending

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `status` | string: one of `pending` | yes |  |
| `interval` | integer | yes | Seconds to wait before polling again. |

<a id="schema-devicelogintoken"></a>

### DeviceLoginToken

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `token` | string | yes | A full-scope CLI token (`mg_cli_…`), shown only in this response. |
| `key_id` | string (uuid) | yes |  |
| `account` | [Account](#schema-account) | yes |  |
| `user` | [User](#schema-user) | yes |  |

<a id="schema-devicelogin"></a>

### DeviceLogin

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `user_code` | string | yes |  |
| `client_name` | string | yes | Where the login comes from, as the CLI described it; may be empty. |
| `created_at` | string (date-time) | yes |  |
| `expires_at` | string (date-time) | yes |  |

<a id="schema-whoami"></a>

### Whoami

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `account` | [Account](#schema-account) | yes |  |
| `user` | [User](#schema-user) or null | yes | The person behind the request; null for an API key whose maker was removed. |
| `auth_method` | string: one of `session`, `api_key`, `cli_token` | yes |  |
| `scope` | [ApiKeyScope](#schema-apikeyscope) | yes |  |
| `key_id` | string (uuid) or null | yes | The API key or CLI token used; null for a web session. |

<a id="schema-signuprequest"></a>

### SignupRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string (email) | yes |  |
| `account_name` | string | yes | Emails from mailgoose's shared sending domain go out under the account's name, so a name with an `@`, one shaped like a domain (`example.com`), or one carrying a well-known brand or a payment term (`PayPal Support`, `Billing`) is refused with a 422 `account_name_not_allowed` whose message says why. Names are compared ignoring case, accents, spaces, punctuation and common lookalike characters. |
| `accepted_terms` | boolean | yes | Must be `true`: the person accepts the current version of the terms of service and the anti-spam policy, which is recorded with the time. Anything else is a 422 `terms_not_accepted`. |

<a id="schema-signinrequest"></a>

### SignInRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string (email) | yes |  |

<a id="schema-codesent"></a>

### CodeSent

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `status` | string: one of `code_sent` | yes |  |
| `message` | string | yes |  |

<a id="schema-sessionrequest"></a>

### SessionRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string (email) | yes |  |
| `code` | string | yes | The six-digit code from the email. |

<a id="schema-clitokenrequest"></a>

### CliTokenRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | string (email) | yes |  |
| `code` | string | yes | The six-digit code from the email. |
| `client_name` | string |  | Names the token, such as the computer's name. Defaults to "CLI sign-up". |

<a id="schema-session"></a>

### Session

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `account` | [Account](#schema-account) | yes |  |
| `user` | [User](#schema-user) | yes |  |
| `expires_at` | string (date-time) | yes |  |

<a id="schema-account"></a>

### Account

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `status` | string: one of `pending`, `active` | yes |  |
| `plan` | string: one of `free`, `paid` | yes |  |
| `suspension` | [AccountSuspension](#schema-accountsuspension) or null | yes | Set while the account is suspended; null otherwise. |
| `in_review` | boolean | yes | True while a new account waits for its sign-up review (MG-66). Until it's approved it can build emails, import contacts and send tests, but can't launch campaigns or take form signups. |
| `sending_mode` | [SendingMode](#schema-sendingmode) | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-accountsuspension"></a>

### AccountSuspension

Why and since when the account is suspended. Nothing is sent from it
and its forms take no signups. Its owner appeals by replying to the
email about it.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `suspended_at` | string (date-time) | yes |  |
| `reason` | string | yes |  |
| `export_until` | string (date-time) | yes | Until when the owner can still sign in to export contacts and campaigns. |

<a id="schema-user"></a>

### User

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `email` | string (email) | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-health"></a>

### Health

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `status` | string: one of `ok` | yes |  |
| `version` | string | yes |  |
| `commit` | string |  |  |
| `build_date` | string |  | When the server binary was built (RFC 3339), if known. |

<a id="schema-emailkind"></a>

### EmailKind

`blocks`: built from blocks in the designer or with block commands.
`html`: hand-written HTML, edited as code only.

Type: string: one of `blocks`, `html`

<a id="schema-color"></a>

### Color

Type: string

<a id="schema-align"></a>

### Align

Type: string: one of `left`, `center`, `right`

<a id="schema-blockid"></a>

### BlockId

Stable for the block's life: edits and moves keep it. Leave it out
when adding a block to get a new one (`b_` and ten letters and
digits). Unique within the document.

Type: string

<a id="schema-emailsettings"></a>

### EmailSettings

The parts of an email outside its content. In a request, fields left
out take their defaults.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subject` | string | yes |  |
| `preview_text` | string | yes | The line inboxes show after the subject. |
| `from_name` | string | yes |  |
| `from_email` | string (email) or null | yes | Must be at one of the account's verified domains to send (the email check says so). |
| `reply_to` | string (email) or null | yes |  |
| `background_color` | [Color](#schema-color) | yes |  |
| `content_width` | integer | yes | Pixels, on desktop. Blocks emails only; html emails ignore it. |

<a id="schema-emailsettingsupdate"></a>

### EmailSettingsUpdate

Some or all settings. Fields left out keep their values.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subject` | string |  |  |
| `preview_text` | string |  |  |
| `from_name` | string |  |  |
| `from_email` | string (email) or null |  |  |
| `reply_to` | string (email) or null |  |  |
| `background_color` | [Color](#schema-color) |  |  |
| `content_width` | integer |  |  |

<a id="schema-headingblock"></a>

### HeadingBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes | One line; merge tags allowed. |
| `level` | integer: one of `1`, `2`, `3` | yes |  |
| `align` | [Align](#schema-align) | yes |  |

<a id="schema-textblock"></a>

### TextBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes | A small Markdown subset: `**bold**`, `*italic*`, `[link text](https://...)`, lists with `- ` or `1. `, and a blank line between paragraphs. Merge tags allowed. |
| `align` | [Align](#schema-align) | yes |  |

<a id="schema-imageblock"></a>

### ImageBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `src` | string (uri) | yes | An http or https address, usually one `mailgoose image upload` gave. |
| `alt` | string | yes |  |
| `href` | string or null | yes | Where a click on the image goes, if anywhere. The same rules as a button's link. |
| `width` | integer or null | yes | Pixels; null for the full content width. |
| `align` | [Align](#schema-align) | yes |  |

<a id="schema-buttonblock"></a>

### ButtonBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes |  |
| `href` | string | yes | An http, https or mailto address, or exactly `{{unsubscribe_url}}`. Other merge tags may come only after a fixed `https://host/` or in a mailto address, so a contact's field can't decide where the link goes. |
| `align` | [Align](#schema-align) | yes |  |
| `background_color` | [Color](#schema-color) | yes |  |
| `text_color` | [Color](#schema-color) | yes |  |

<a id="schema-dividerblock"></a>

### DividerBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `color` | [Color](#schema-color) | yes |  |
| `thickness` | integer | yes |  |

<a id="schema-spacerblock"></a>

### SpacerBlock

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `height` | integer | yes |  |

<a id="schema-socialblock"></a>

### SocialBlock

A row (or column) of links to social profiles, each shown as the
network's icon, its name, or both. The icons are PNGs the API serves
at `/assets/social/`, in the network's own colors (`brand`), near
black (`dark`; Facebook stays blue) or white (`light`, for dark
backgrounds). A block saved without the style fields reads with
their defaults.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `links` | array of object | yes |  |
| `display` | string: one of `icons`, `icons_and_text`, `text` | yes | Icons only, icons with the link's name, or names only. |
| `color` | string: one of `brand`, `dark`, `light` | yes |  |
| `size` | integer: one of `32`, `40`, `48` | yes | The icons' height in pixels. |
| `spacing` | integer | yes | Pixels between links. |
| `layout` | string: one of `horizontal`, `vertical` | yes | In a row (wrapping on narrow screens) or one link a line. |
| `align` | [Align](#schema-align) | yes |  |

<a id="schema-footerblock"></a>

### FooterBlock

The locked last block of every blocks email. Rendering adds the
account's postal address and the unsubscribe link; `text` is an
optional line above them.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes |  |

<a id="schema-columnsblock"></a>

### ColumnsBlock

A row of one to four columns, each holding blocks other than columns
and the footer. `layout` gives the columns' relative widths: `1`,
`1:1`, `1:1:1` and `1:1:1:1` are equal columns, and `1:2`, `2:1`,
`1:3` and `3:1` are uneven splits. `columns` must hold one entry per
column in the layout; leave it out when adding a block and it starts
with that many empty columns. Changing `layout` with an update adds
empty columns, or drops the last ones if they're empty (a 422 if one
still holds blocks). Columns stack full-width on narrow screens.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `layout` | string: one of `1`, `1:1`, `1:1:1`, `1:1:1:1`, `1:2`, `2:1`, `1:3`, `3:1` | yes |  |
| `columns` | array of object | yes |  |

<a id="schema-columncontentblock"></a>

### ColumnContentBlock

A block that can go inside a column.

Type: [HeadingBlock](#schema-headingblock) or [TextBlock](#schema-textblock) or [ImageBlock](#schema-imageblock) or [ButtonBlock](#schema-buttonblock) or [DividerBlock](#schema-dividerblock) or [SpacerBlock](#schema-spacerblock) or [SocialBlock](#schema-socialblock)

<a id="schema-block"></a>

### Block

One block of a document, by `type` (DES-2).

Type: [HeadingBlock](#schema-headingblock) or [TextBlock](#schema-textblock) or [ImageBlock](#schema-imageblock) or [ButtonBlock](#schema-buttonblock) or [DividerBlock](#schema-dividerblock) or [SpacerBlock](#schema-spacerblock) or [ColumnsBlock](#schema-columnsblock) or [SocialBlock](#schema-socialblock) or [FooterBlock](#schema-footerblock)

<a id="schema-blockdocument"></a>

### BlockDocument

A blocks email's settings and content, schema version 1. Blocks come
in order, at most 200 counting those inside columns, and the last is
the footer. Unknown block types and fields are refused. In a
request, `schema_version` may be left out, and so may block ids and
fields that have defaults.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `schema_version` | integer | yes |  |
| `settings` | [EmailSettings](#schema-emailsettings) | yes |  |
| `blocks` | array of [Block](#schema-block) | yes |  |

<a id="schema-htmldocument"></a>

### HtmlDocument

An html email's settings and its markup. importEmailHtml lists the checks the markup must pass.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `schema_version` | integer | yes |  |
| `settings` | [EmailSettings](#schema-emailsettings) | yes |  |
| `html` | string | yes |  |

<a id="schema-emaildocument"></a>

### EmailDocument

A BlockDocument for a blocks email, an HtmlDocument for an html one.

Type: [BlockDocument](#schema-blockdocument) or [HtmlDocument](#schema-htmldocument)

<a id="schema-email"></a>

### Email

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes | For the account's own use; recipients never see it. |
| `kind` | [EmailKind](#schema-emailkind) | yes |  |
| `version` | integer | yes | Goes up by one with every save. Updates name the version they read. |
| `document` | [EmailDocument](#schema-emaildocument) | yes |  |
| `automations` | array of [AutomationRef](#schema-automationref) | yes | The automations whose draft or live version sends this email, by name. While any does, the email can't be deleted. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-emailsummary"></a>

### EmailSummary

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `kind` | [EmailKind](#schema-emailkind) | yes |  |
| `version` | integer | yes |  |
| `subject` | string | yes |  |
| `block_count` | integer | yes | Blocks at the top level, footer included; 0 for an html email. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-formfieldinputblock"></a>

### FormFieldInputBlock

The email, first name or last name box. A form has exactly one
`email` block, always required, and at most one of each name. Posts
as `email`, `first_name` or `last_name`.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string: one of `email`, `first_name`, `last_name` | yes |  |
| `label` | string | yes | One line. Empty takes the default ("Email", "First name", "Last name"). |
| `placeholder` | string | yes |  |
| `required` | boolean | yes | Always true for email. |

<a id="schema-formcontactfieldblock"></a>

### FormContactFieldBlock

One of the account's contact fields, by `key`, as a text box or a
dropdown. Each field at most once on a form, and never both shown
and hidden. A dropdown stores the picked option's text. Posts as
`field_<key>` (MG-150).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `key` | string | yes | The contact field's key; 422 `unknown_field` if the account has none with it. |
| `input` | string: one of `text`, `dropdown` | yes |  |
| `label` | string | yes | One line. Empty takes the field's name. |
| `placeholder` | string | yes | Text inputs only. |
| `required` | boolean | yes |  |
| `options` | array of string | yes | A dropdown's choices, 1 to 50, each one line of up to 100 characters; none for a text input. |

<a id="schema-formtagchoice"></a>

### FormTagChoice

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `tag_id` | string (uuid) | yes |  |
| `label` | string | yes | One line. Empty takes the tag's name. |

<a id="schema-formtagchoicesblock"></a>

### FormTagChoicesBlock

A question and 1 to 20 of the account's tags as tick boxes; a ticked
one adds its tag (it never removes one). Each tag is offered once
on a form. A deleted tag drops off; a block left with none is the
form's `tag_choices_empty` problem.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `question` | string | yes | One line. Empty takes "I'm interested in". |
| `choices` | array of [FormTagChoice](#schema-formtagchoice) | yes |  |
| `required` | boolean | yes | At least one must be ticked. |

<a id="schema-formconsentblock"></a>

### FormConsentBlock

A tick box with its text, always required. At most one on a form.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes | The Markdown subset of a text block, so it can link to a privacy policy. |

<a id="schema-formhiddenblock"></a>

### FormHiddenBlock

Sets one contact field to a fixed value on every signup, by the
server: nothing is drawn or posted. Counts toward the 30 blocks.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `key` | string | yes | The contact field's key. |
| `value` | string | yes | One line. |

<a id="schema-formimageblock"></a>

### FormImageBlock

An image block as in an email, without a link, so a click doesn't leave the page.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `src` | string (uri) | yes |  |
| `alt` | string | yes |  |
| `width` | integer or null | yes |  |
| `align` | [Align](#schema-align) | yes |  |

<a id="schema-formbuttonblock"></a>

### FormButtonBlock

The submit button, exactly one, always the last block.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | [BlockId](#schema-blockid) | yes |  |
| `type` | string | yes |  |
| `text` | string | yes | One line. |
| `align` | string: one of `left`, `center`, `right`, `full` | yes | `full` is the form's whole width. |
| `background_color` | [Color](#schema-color) | yes |  |
| `text_color` | [Color](#schema-color) | yes |  |

<a id="schema-formblock"></a>

### FormBlock

One block of a form's layout, by `type` (MG-149). Field blocks:
`email`, `first_name`, `last_name`, `field` (a contact field),
`tag_choices`, `consent` and `hidden`. Content blocks, as in an
email: `heading`, `text`, `image` (no link), `divider` and
`spacer`. And the `button`, last. Unknown types and fields are
refused.

Type: [FormFieldInputBlock](#schema-formfieldinputblock) or [FormContactFieldBlock](#schema-formcontactfieldblock) or [FormTagChoicesBlock](#schema-formtagchoicesblock) or [FormConsentBlock](#schema-formconsentblock) or [FormHiddenBlock](#schema-formhiddenblock) or [HeadingBlock](#schema-headingblock) or [TextBlock](#schema-textblock) or [FormImageBlock](#schema-formimageblock) or [DividerBlock](#schema-dividerblock) or [SpacerBlock](#schema-spacerblock) or [FormButtonBlock](#schema-formbuttonblock)

<a id="schema-formfield"></a>

### FormField

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string: one of `email`, `first_name`, `last_name` | yes |  |
| `label` | string |  | What the field is called on the form. Empty takes the default ("Email", "First name", "Last name"). |
| `required` | boolean |  | Email is always required. |

<a id="schema-form"></a>

### Form

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `blocks` | array of [FormBlock](#schema-formblock) | yes | The form's layout, in order, one column: at most 30 blocks, exactly one `email` block and one `button`, which is always last. |
| `width` | integer | yes | The form's maximum width in pixels. |
| `version` | integer | yes | Goes up by one with every save. Send it back with a change to updateForm to catch saves made elsewhere. |
| `fields` | array of [FormField](#schema-formfield) | yes | The email, first name and last name blocks, in order, as a plain list: worked out from `blocks`, for code written before them. |
| `tags` | array of [TagRef](#schema-tagref) | yes | Tags put on everyone who signs up with the form. |
| `button_text` | string | yes | The button block's words. |
| `success_message` | string | yes | Shown after someone signs up, unless there's a redirect_url. |
| `redirect_url` | string or null | yes | Where people go after signing up, instead of seeing the success message. |
| `double_opt_in` | boolean | yes | When on, people get an email to confirm before they're subscribed. |
| `confirm_subject` | string | yes | The confirmation email's subject. |
| `confirm_text` | string | yes | The confirmation email's text, above its confirm link. |
| `signups` | integer | yes | How many submissions the form has taken, bots' left out. A person who signs up twice counts twice. |
| `confirmations` | integer | yes | How many confirm links from the form's confirmation emails have been used. |
| `hosted` | boolean | yes | Whether the form's own page is on: a link to share where there's no site to put the form on, at `hosted_url`. On for every form unless switched off; when off, the page answers 404 and the embed code still works. |
| `hosted_url` | string (uri) or null | yes | The form's own page, which draws the form and takes signups (with or without JavaScript); null when `hosted` is off. A draft form's page says it isn't taking signups yet, and the page of an account that can't take signups says so. The page isn't indexed by search engines. |
| `page_title` | string | yes | The hosted page's title; empty means the account's name, which is what the page then shows. |
| `hosted_signups` | integer | yes | How many of `signups` came through the hosted page. Their consent records have `source` `hosted`. |
| `draft` | boolean | yes | True for a form a Mailchimp import made that hasn't been saved since: it takes no signups, and its public endpoint answers 403 `form_draft`. Saving it (any `PATCH`, even an empty one) makes it live. |
| `problems` | array of [FormProblem](#schema-formproblem) |  | Only on getting one form: what stops it taking signups, empty when it can. `draft`: a Mailchimp import made the form and it hasn't been saved yet. `no_verified_from`: the form uses double opt-in and the account has no From address on a verified sending domain to send the confirmation email from. `signup_cap_reached`: the form has added its daily cap of new contacts (1,000 by default) in the last 24 hours, so its public endpoint answers 429 `form_signup_limit` until older signups age out; the message says when. `tag_choices_empty`: a `tag_choices` block offers no tags, since the tags it offered were deleted, so the form leaves it out; signups still work. |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-formproblem"></a>

### FormProblem

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string | yes |  |
| `message` | string | yes |  |
| `hint` | string | yes |  |

<a id="schema-image"></a>

### Image

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `url` | string (uri) | yes | Where the image is served from; use it as an image block's `src`. |
| `file_name` | string | yes | The uploaded file's name, for showing; empty if none was given. |
| `content_type` | string: one of `image/jpeg`, `image/png`, `image/gif`, `image/webp` | yes |  |
| `bytes` | integer | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-imagelist"></a>

### ImageList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Image](#schema-image) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-uploadimagerequest"></a>

### UploadImageRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | string (byte) | yes | The file, in standard base64 with padding. Anything else is a 400. |
| `file_name` | string |  | The file's name, for showing in lists. It doesn't decide the type. |

<a id="schema-formlist"></a>

### FormList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [Form](#schema-form) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createformrequest"></a>

### CreateFormRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `blocks` | array of [FormBlock](#schema-formblock) |  | The whole layout, checked as one; see Form's `blocks`. Block ids and fields with defaults may be left out. |
| `width` | integer |  | The form's maximum width in pixels (420 when a new form leaves it out). |
| `fields` | array of [FormField](#schema-formfield) |  |  |
| `tag_ids` | array of string (uuid) |  |  |
| `button_text` | string |  |  |
| `success_message` | string |  |  |
| `redirect_url` | string |  | A full https:// address, or empty for none. |
| `double_opt_in` | boolean |  |  |
| `confirm_subject` | string |  |  |
| `confirm_text` | string |  |  |
| `hosted` | boolean |  | Switches the form's own page on or off (on when left out); see Form's `hosted`. |
| `page_title` | string |  | The hosted page's title, one line; empty for the account's name. |

<a id="schema-updateformrequest"></a>

### UpdateFormRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  |  |
| `version` | integer |  | The form's `version` when you read it; a different one is a 409 `form_changed` and nothing changes. Left out, the change is saved whatever the version. |
| `blocks` | array of [FormBlock](#schema-formblock) |  | The whole layout, checked as one; see Form's `blocks`. Block ids and fields with defaults may be left out. |
| `width` | integer |  | The form's maximum width in pixels (420 when a new form leaves it out). |
| `fields` | array of [FormField](#schema-formfield) |  |  |
| `tag_ids` | array of string (uuid) |  |  |
| `button_text` | string |  |  |
| `success_message` | string |  |  |
| `redirect_url` | string |  |  |
| `double_opt_in` | boolean |  |  |
| `confirm_subject` | string |  |  |
| `confirm_text` | string |  |  |
| `hosted` | boolean |  | Switches the form's own page on or off; see Form's `hosted`. |
| `page_title` | string |  | The hosted page's title, one line; empty for the account's name. |

<a id="schema-formembed"></a>

### FormEmbed

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `action_url` | string | yes | Where the form posts. |
| `hosted_url` | string (uri) or null | yes | The form's own page, a link to share instead of the code; null when the form's `hosted` is off. |
| `html` | string | yes | The form, with its styles. Works without JavaScript. |
| `script` | string | yes | Optional. Paste it after the form to show the result in the page. |

<a id="schema-campaignstatus"></a>

### CampaignStatus

`draft` is being set up; `scheduled` is launched and waiting for its
send time; `sending`, then `sent`. `cancelled` was stopped by the
account, `paused` by us mid-send, and `failed` couldn't finish.

Type: string: one of `draft`, `scheduled`, `sending`, `sent`, `cancelled`, `paused`, `failed`

<a id="schema-campaignrecipients"></a>

### CampaignRecipients

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `all` | boolean | yes | True sends to every subscribed contact; tags is then empty and segment null. |
| `tags` | array of [TagRef](#schema-tagref) | yes | Otherwise the subscribed contacts with any of these tags. |
| `segment` | [SegmentRef](#schema-segmentref) or null | yes | Or a saved segment's subscribed contacts, worked out at launch. Null otherwise, and for a launched campaign whose segment was deleted since. |

<a id="schema-segmentref"></a>

### SegmentRef

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |

<a id="schema-recipientsinput"></a>

### RecipientsInput

Exactly one of: `{"all": true}` for every subscribed contact,
`{"tag_ids": [...]}` for those with any of the tags, or
`{"segment_id": "..."}` for a saved segment's subscribed contacts,
worked out at launch.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `all` | boolean |  |  |
| `tag_ids` | array of string (uuid) |  |  |
| `segment_id` | string (uuid) |  |  |

<a id="schema-campaign"></a>

### Campaign

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `email_id` | string or null | yes | The email it sends. Null when a draft's email was deleted. |
| `recipients` | [CampaignRecipients](#schema-campaignrecipients) | yes |  |
| `recipient_count` | integer |  | How many contacts the recipients reach now. Single-campaign responses only. |
| `send_at` | string (date-time) or null | yes | When it goes out; null for when it's launched. |
| `tracking` | boolean | yes | Whether opens and clicks are counted, with mailgoose's own open pixel and link redirects. On by default; off means no pixel and no rewritten links. The unsubscribe link is never rewritten. |
| `status` | [CampaignStatus](#schema-campaignstatus) | yes |  |
| `version` | integer | yes | Goes up with every change. |
| `last_test` | [CampaignTest](#schema-campaigntest) or null | yes | The campaign's last test send; null before the first. |
| `launch` | [CampaignLaunch](#schema-campaignlaunch) or null | yes | When the campaign was launched, to how many and for how many credits; null for a draft. |
| `slice` | [CampaignSlice](#schema-campaignslice) |  |  |
| `created_at` | string (date-time) | yes |  |
| `updated_at` | string (date-time) | yes |  |

<a id="schema-campaignsummary"></a>

### CampaignSummary

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `recipients` | integer | yes | Copies sent. |
| `delivered` | integer | yes | Copies SES delivered to the receiving mail server. |
| `bounced` | integer | yes | Copies that hard bounced. |
| `opens` | integer or null | yes | Copies opened at least once; null when the campaign wasn't tracked. |
| `clicks` | integer or null | yes | Copies with at least one click; null when the campaign wasn't tracked. |
| `delivered_rate` | number | yes | Delivered as a share of copies sent, from 0 to 1. |
| `bounce_rate` | number | yes | Bounced as a share of copies sent, from 0 to 1. |
| `open_rate` | number or null | yes | Opens as a share of delivered, from 0 to 1; null when the campaign wasn't tracked. |
| `click_rate` | number or null | yes | Clicks as a share of delivered, from 0 to 1; null when the campaign wasn't tracked. |
| `archived` | boolean | yes | True when these are the numbers saved 12 months after launch. |

<a id="schema-campaignslice"></a>

### CampaignSlice

A new account's campaign goes out first to a slice of its
recipients, picked at random, then waits for bounces and complaints
before the rest is released (MG-62). An account is new for its
first 30 days or its first 3 launched campaigns, whichever ends
later. Present only on a campaign launched in a slice.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `state` | string: one of `sending_slice`, `slice_hold`, `held`, `released`, `stopped`, `cancelled` | yes | `sending_slice`: the slice is going out. `slice_hold`: the slice is out and the rest waits until `release_at`. `held`: the slice went over the early-warning limits for complaints or hard bounces, so the account's limit is lowered and the rest waits until `release_at`, when it's checked again. `released`: the rest was let go. `stopped`: the slice went over the limits that pause an account, so the rest was never sent and its credits came back. `cancelled`: the campaign was cancelled, stopped or its account suspended before the rest went, so the rest was never sent and its credits came back. While the rest waits, the campaign can be cancelled. |
| `size` | integer | yes | How many recipients the slice went to. |
| `release_at` | string (date-time) or null | yes | When the rest is checked and released, while it waits; null otherwise. |

<a id="schema-campaignreport"></a>

### CampaignReport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `campaign_id` | string (uuid) | yes |  |
| `status` | [CampaignStatus](#schema-campaignstatus) | yes |  |
| `launched_at` | string (date-time) or null | yes | When it was launched; null for a draft. |
| `tracking` | boolean | yes | Whether opens and clicks were counted. |
| `recipients` | integer | yes | Copies sent. |
| `delivered` | integer | yes | Copies SES delivered to the receiving mail server. |
| `bounced` | integer | yes | Copies that hard bounced. |
| `complaints` | integer | yes | Copies marked as spam. |
| `unsubscribes` | integer | yes | People who unsubscribed from this campaign's link. |
| `opens` | [ReportOpens](#schema-reportopens) or null | yes | Null when the campaign wasn't tracked. |
| `clicks` | [ReportClicks](#schema-reportclicks) or null | yes | Null when the campaign wasn't tracked. |
| `credits_used` | integer | yes | Credits the campaign took. While it's sending, this includes the credits held for copies still to go. |
| `links` | array of [ReportLink](#schema-reportlink) | yes | Clicks per link, in the email's order; only links someone clicked. |
| `archived` | boolean | yes | True when the raw events are gone and these are the numbers saved 12 months after launch. |
| `as_of` | string (date-time) | yes | When these numbers were counted. |

<a id="schema-reportopens"></a>

### ReportOpens

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `unique` | integer | yes | Copies opened at least once (or clicked). |
| `estimated` | boolean | yes | Always true, kept for older clients; show opens as a plain number. Opens come from a tracking pixel, and some mail apps load it without anyone reading the email, so they run high. |

<a id="schema-reportclicks"></a>

### ReportClicks

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `unique` | integer | yes | Copies with at least one click. |
| `total` | integer | yes | All clicks. |

<a id="schema-reportlink"></a>

### ReportLink

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `position` | integer | yes | The link's place among the email's links, from 1. |
| `url` | string | yes | Where it goes. When merge tags make it differ between copies, only the site (scheme and host), so no one person's link shows. |
| `varies` | boolean | yes | True when the address differs between copies. |
| `unique_clicks` | integer | yes |  |
| `total_clicks` | integer | yes |  |

<a id="schema-campaignlaunch"></a>

### CampaignLaunch

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `at` | string (date-time) | yes | When it was launched. |
| `recipient_count` | integer | yes | Who it goes to, fixed at launch. |
| `credits_reserved` | integer | yes | Credits held for them; any not used are given back. |

<a id="schema-launchcampaignrequest"></a>

### LaunchCampaignRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `confirm` | string |  | The code from the launch summary, given only after the person said yes to it. Any case; the dash is optional. |

<a id="schema-reschedulecampaignrequest"></a>

### RescheduleCampaignRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `send_at` | string (date-time) | yes | The new send time, with its offset; stored in UTC. |

<a id="schema-launchresult"></a>

### LaunchResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `campaign` | [Campaign](#schema-campaign) | yes |  |
| `recipient_count` | integer | yes | Who the campaign goes to, fixed at launch. |
| `credits_reserved` | integer | yes | Credits held for them now. |

<a id="schema-campaigntest"></a>

### CampaignTest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `at` | string (date-time) | yes | When the test went out. |
| `version` | integer | yes | The campaign's version it was made from. |
| `email_version` | integer | yes | The email's version it was made from. |

<a id="schema-testcampaignrequest"></a>

### TestCampaignRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `to` | array of string (email) |  | Who gets the test. Left out or empty, the account owner. |

<a id="schema-testsendresult"></a>

### TestSendResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `campaign` | [Campaign](#schema-campaign) | yes |  |
| `to` | array of string | yes | Who each copy went to. |
| `sent_today` | integer | yes | Test emails the account sent in the last 24 hours, these included. |
| `daily_limit` | integer | yes | Test emails an account can send in any 24 hours. |
| `from` | [MailAddress](#schema-mailaddress) | yes |  |
| `reply_to` | array of [MailAddress](#schema-mailaddress) | yes |  |
| `shared_domain` | boolean | yes | True when the test went from mailgoose's shared sending domain (MG-85), because the email's From isn't on a verified domain of the account: `from` is the account's shared address and replies go to `sender`. Adding the sender's domain would do better for deliverability and trust. |
| `sender` | string or null | yes | The verified address the email was set to go from, when `shared_domain`; null otherwise. |
| `default_from` | boolean | yes | True when neither the email nor the account sets a From, so the test went as the owner's own sign-in address (`sender`) by default (MG-108): from the account's shared address, with replies to the sign-in address. Only with shared sending on and no verified domain on the account; otherwise a missing From is refused with `missing_from`. |

<a id="schema-mailaddress"></a>

### MailAddress

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `email` | string | yes |  |

<a id="schema-reportactivity"></a>

### ReportActivity

`opened`, `clicked`, `bounced` (hard bounces), `complained` and
`unsubscribed` list who did; `not_opened` and `not_clicked` list
who got the email (it was delivered) and didn't.

Type: string: one of `opened`, `not_opened`, `clicked`, `not_clicked`, `bounced`, `complained`, `unsubscribed`

<a id="schema-reportrecipientlist"></a>

### ReportRecipientList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [ReportRecipient](#schema-reportrecipient) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-reportrecipient"></a>

### ReportRecipient

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `contact_id` | string (uuid) | yes |  |
| `email` | string | yes |  |
| `first_name` | string or null | yes |  |
| `last_name` | string or null | yes |  |
| `at` | string (date-time) or null | yes | When it first happened: the first open or click (of `link`, when given), the bounce, the complaint or the unsubscribe. Null for `not_opened` and `not_clicked`. |

<a id="schema-campaignlist"></a>

### CampaignList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [CampaignListItem](#schema-campaignlistitem) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-campaignlistitem"></a>

### CampaignListItem

Type: [Campaign](#schema-campaign) and object

<a id="schema-createcampaignrequest"></a>

### CreateCampaignRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `email_id` | string (uuid) | yes |  |
| `recipients` | [RecipientsInput](#schema-recipientsinput) | yes |  |
| `send_at` | string (date-time) or null |  | A time in the next year; null or left out sends when launched. |
| `tracking` | boolean |  | Count opens and clicks (the default, true), or not. |

<a id="schema-updatecampaignrequest"></a>

### UpdateCampaignRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  |  |
| `email_id` | string (uuid) |  |  |
| `recipients` | [RecipientsInput](#schema-recipientsinput) |  |  |
| `send_at` | string (date-time) or null |  | A time in the next year; null sends when launched. |
| `tracking` | boolean |  | Count opens and clicks (the default, true), or not. |
| `version` | integer |  | The version you read; the change is refused if the campaign changed since. |

<a id="schema-recipientcountrequest"></a>

### RecipientCountRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `recipients` | [RecipientsInput](#schema-recipientsinput) | yes |  |

<a id="schema-recipientcount"></a>

### RecipientCount

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `recipient_count` | integer | yes |  |

<a id="schema-emaillist"></a>

### EmailList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [EmailSummary](#schema-emailsummary) | yes |  |
| `next_cursor` | string or null | yes |  |

<a id="schema-createemailrequest"></a>

### CreateEmailRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes |  |
| `kind` | [EmailKind](#schema-emailkind) |  |  |
| `document` | [EmailDocument](#schema-emaildocument) |  |  |

<a id="schema-updateemailrequest"></a>

### UpdateEmailRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `name` | string |  |  |
| `settings` | [EmailSettingsUpdate](#schema-emailsettingsupdate) |  |  |

<a id="schema-replaceemaildocumentrequest"></a>

### ReplaceEmailDocumentRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `document` | [EmailDocument](#schema-emaildocument) | yes |  |

<a id="schema-importemailhtmlrequest"></a>

### ImportEmailHtmlRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `html` | string | yes | The whole markup. Over 102 KB is refused as `too_large`. |

<a id="schema-importemailhtmlresult"></a>

### ImportEmailHtmlResult

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email` | [Email](#schema-email) | yes |  |
| `warnings` | array of [HtmlIssue](#schema-htmlissue) | yes | CSS that some clients drop; the email still sends. |

<a id="schema-htmlissue"></a>

### HtmlIssue

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `line` | integer | yes | The line it's on, counting from 1. |
| `code` | string: one of `malformed_markup`, `script`, `form`, `iframe`, `embedded_object`, `external_stylesheet`, `event_handler`, `javascript_url`, `data_url`, `redirect`, `missing_unsubscribe`, `merge_tag_link`, `too_large`, `mailchimp_merge_tag`, `unsupported_css` | yes |  |
| `message` | string | yes |  |

<a id="schema-emailcheck"></a>

### EmailCheck

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `ok` | boolean | yes | True when there are no errors, so the email can be sent. |
| `errors` | array of [EmailCheckIssue](#schema-emailcheckissue) | yes |  |
| `warnings` | array of [EmailCheckIssue](#schema-emailcheckissue) | yes |  |

<a id="schema-emailcheckissue"></a>

### EmailCheckIssue

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `code` | string: one of `missing_subject`, `missing_from`, `unverified_from`, `unverified_reply_to`, `missing_postal_address`, `empty_email`, `merge_tag`, `missing_unsubscribe`, `broken_link`, `too_large`, `invalid_html`, `unsafe_link`, `insecure_link`, `link_unreachable`, `link_not_checked`, `link_safety_not_checked`, `missing_alt`, `near_size_limit`, `unsupported_css`, `merge_tag_no_fallback`, `shared_domain` | yes |  |
| `message` | string | yes |  |
| `path` | string |  | The block field or setting it's about, such as `blocks[2].alt` or `settings.subject`. |
| `line` | integer |  | The line of an html email's markup it's on. |
| `url` | string |  | The link it's about. |

<a id="schema-duplicateemailrequest"></a>

### DuplicateEmailRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string |  |  |

<a id="schema-addemailblockrequest"></a>

### AddEmailBlockRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `block` | object | yes | A Block with at least its `type`. `id` and fields with defaults may be left out. A footer can't be added; every blocks email already has one. |
| `after` | [BlockId](#schema-blockid) |  |  |
| `index` | integer |  |  |
| `parent_id` | [BlockId](#schema-blockid) |  |  |
| `column` | integer |  | Which column of `parent_id`, 0 first (left). |

<a id="schema-updateemailblockrequest"></a>

### UpdateEmailBlockRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `fields` | object | yes | The block's fields to set, by name, as in its Block schema. Not `id` or `type`. |

<a id="schema-moveemailblockrequest"></a>

### MoveEmailBlockRequest

The new place, as in BlockPlace.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `version` | integer | yes | The version you read. |
| `after` | [BlockId](#schema-blockid) |  |  |
| `index` | integer |  |  |
| `parent_id` | [BlockId](#schema-blockid) |  |  |
| `column` | integer |  | Which column of `parent_id`, 0 first (left). |

<a id="schema-emailblockentry"></a>

### EmailBlockEntry

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `block` | [Block](#schema-block) | yes |  |
| `path` | string | yes | The block's place, as in an `invalid_document` error, such as `blocks[2].columns[0].blocks[1]`. |
| `parent_id` | string or null | yes | The columns block holding it; null at the top level. |
| `column` | integer or null | yes | Which column of `parent_id` holds it; null at the top level. |
| `index` | integer | yes | Its place in its list, 0 first. |

<a id="schema-emailblocklist"></a>

### EmailBlockList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `email_id` | string (uuid) | yes |  |
| `version` | integer | yes |  |
| `data` | array of [EmailBlockEntry](#schema-emailblockentry) | yes |  |

<a id="schema-emailblockchange"></a>

### EmailBlockChange

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `block` | [EmailBlockEntry](#schema-emailblockentry) | yes |  |
| `email` | [Email](#schema-email) | yes |  |

<a id="schema-error"></a>

### Error

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `error` | object | yes |  |

<a id="schema-adminreasonrequest"></a>

### AdminReasonRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `reason` | string | yes | Why, for the admin log (and, for a pause, the account). At most 500 characters. |

<a id="schema-granttesterrequest"></a>

### GrantTesterRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `until` | string (date-time) |  | When it stops sending; at most 366 days away. Left out, it's 30 days from now. |
| `credits` | integer |  | Its sends for its life, counted from when it first became a tester. Left out, it's 500. |
| `reason` | string | yes | Why, for the admin log. At most 500 characters. |

<a id="schema-grantcreditsrequest"></a>

### GrantCreditsRequest

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `amount` | integer | yes |  |
| `reason` | string | yes |  |

<a id="schema-adminrates"></a>

### AdminRates

Copies sent, and the recipients who hard bounced or complained.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `sent` | integer | yes |  |
| `hard_bounces` | integer | yes |  |
| `complaints` | integer | yes |  |

<a id="schema-adminaccountsummary"></a>

### AdminAccountSummary

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `status` | string | yes |  |
| `plan` | string | yes |  |
| `owner_email` | string or null | yes |  |
| `sending_paused_at` | string (date-time) or null | yes |  |
| `sending_paused_reason` | string or null | yes |  |
| `suspended_at` | string (date-time) or null | yes | When the account was suspended (MG-65); null when it isn't. |
| `suspended_reason` | string or null | yes |  |
| `suspended_by` | string or null | yes | The admin's address, `mailgoosed`, or `automatic`. |
| `review` | string or null: one of `waiting`, `approved`, `rejected`, `<nil>` | yes | The sign-up review (MG-66); null for an account that never needed one. |
| `review_flags` | array of string: one of `disposable_domain`, `ip_burst`, `suspended_ip`, `suspended_domain` | yes | What looked risky at sign-up: a disposable address, more than 3 accounts from its IP in 24 hours, or an IP or company domain shared with a suspended account. Empty when nothing did. |
| `review_at` | string (date-time) or null | yes | When the account started waiting for review. |
| `sending_mode` | [SendingMode](#schema-sendingmode) | yes |  |
| `test_addresses_confirmed` | integer | yes | Test addresses whose link was used (MG-80). |
| `test_addresses_pending` | integer | yes | Test addresses whose link hasn't been used yet. |
| `tester_until` | string (date-time) or null | yes | When a tester account's period ends or ended (MG-86); null when it isn't a tester. Once it has passed the account sends nothing, including batches already on the send queue (MG-107), until an admin extends or revokes it. |
| `created_at` | string (date-time) | yes |  |

<a id="schema-adminaccountlist"></a>

### AdminAccountList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AdminAccountSummary](#schema-adminaccountsummary) | yes |  |
| `next_cursor` | null | yes |  |

<a id="schema-admindeliverabilityrates"></a>

### AdminDeliverabilityRates

Campaign copies sent in the window, and the recipients whose hard
bounce or complaint was reported in it, with the rates as
percentages (rounded to 4 places; null when nothing was sent in the
window).

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `sent` | integer | yes |  |
| `hard_bounces` | integer | yes |  |
| `complaints` | integer | yes |  |
| `hard_bounce_percent` | number or null | yes |  |
| `complaint_percent` | number or null | yes |  |

<a id="schema-adminaccountdeliverability"></a>

### AdminAccountDeliverability

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `account_id` | string (uuid) | yes |  |
| `account_name` | string | yes |  |
| `owner_email` | string or null | yes |  |
| `sending_mode` | [SendingMode](#schema-sendingmode) | yes |  |
| `tester_until` | string (date-time) or null | yes | When its tester account (MG-86) ends, or ended; null when it isn't a tester account. |
| `sending_paused_at` | string (date-time) or null | yes | When its sending was paused; null when it isn't. |
| `suspended_at` | string (date-time) or null | yes | When it was suspended; null when it isn't. |
| `throttled_until` | string (date-time) or null | yes | When its early-warning throttle lifts; null when it isn't throttled. |
| `last_24_hours` | [AdminDeliverabilityRates](#schema-admindeliverabilityrates) | yes |  |
| `last_7_days` | [AdminDeliverabilityRates](#schema-admindeliverabilityrates) | yes |  |
| `over_warning` | boolean | yes | Whether its last 7 days are over the early warning, as the daily digest judges them: see `early_warning`. |

<a id="schema-adminearlywarning"></a>

### AdminEarlyWarning

The early warning: over `complaint_percent` complaints (and at least
`min_complaints` of them) or over `hard_bounce_percent` hard
bounces, on `min_copies` or more copies.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `complaint_percent` | number | yes |  |
| `hard_bounce_percent` | number | yes |  |
| `min_complaints` | integer | yes |  |
| `min_copies` | integer | yes |  |

<a id="schema-adminsendthroughput"></a>

### AdminSendThroughput

How fast campaign copies went out over the last 24 hours, across
every account (MG-91), from the send batches that sent at least one
copy and finished in the window. SES mailbox simulator copies
count: they're real SES calls. Rates are rounded to 2 places, and
null when no time was spent sending.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `since` | string (date-time) | yes | The window's start; it runs to now. |
| `batches` | integer | yes |  |
| `copies` | integer | yes | Copies those batches sent. |
| `busy_seconds` | number | yes | Seconds when at least one batch was sending (overlapping batches merged). Time between batches isn't counted. |
| `copies_per_second` | number or null | yes | `copies` over `busy_seconds`: the platform's rate while it was sending, to set against `send_rate_per_second`. |
| `batch_seconds` | number | yes | The batches' send times added up. |
| `per_batch_copies_per_second` | number or null | yes | `copies` over `batch_seconds`: how fast one batch sends. It matches `copies_per_second` when batches don't overlap (one worker); batches that ran at once shared the rate. |
| `send_rate_per_second` | integer | yes | The configured `SEND_RATE_PER_SECOND`, the most copies a second across every worker. |

<a id="schema-admindeliverabilityreport"></a>

### AdminDeliverabilityReport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AdminAccountDeliverability](#schema-adminaccountdeliverability) | yes |  |
| `next_cursor` | null | yes |  |
| `total` | integer | yes | Every account in the report, including those over `limit`. |
| `early_warning` | [AdminEarlyWarning](#schema-adminearlywarning) | yes |  |
| `send_throughput` | [AdminSendThroughput](#schema-adminsendthroughput) | yes |  |

<a id="schema-admintablesize"></a>

### AdminTableSize

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `table` | string | yes |  |
| `row_estimate` | integer or null | yes | The planner's estimate of its rows (`pg_class.reltuples`), not an exact count; null when the table has never been analysed. |
| `total_bytes` | integer | yes | Its size with indexes and TOAST (`pg_total_relation_size`). |
| `total_bytes_7_days_ago` | integer or null | yes | Its size as recorded on `compared_with_day`; null with no record from that day. |
| `change_7_days_bytes` | integer or null | yes | `total_bytes` less `total_bytes_7_days_ago` (negative when it shrank); null with no record from `compared_with_day`. |

<a id="schema-adminstoragereport"></a>

### AdminStorageReport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AdminTableSize](#schema-admintablesize) | yes | `campaign_recipients` and `send_events` first, then the largest other tables. |
| `next_cursor` | null | yes |  |
| `total` | integer | yes | Every table in the database, including those over `limit`. |
| `total_bytes` | integer | yes | Every table's `total_bytes` added up. |
| `compared_with_day` | string (date) | yes | The UTC day, 7 days before today, whose recorded sizes the change is against. |

<a id="schema-adminheldimport"></a>

### AdminHeldImport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `file_name` | string or null | yes |  |
| `total_rows` | integer | yes |  |
| `hold_reason` | string | yes |  |
| `list_source` | string or null | yes |  |
| `list_source_detail` | string or null | yes |  |
| `checks` | object | yes | What the import's checks found. `shared_addresses` is how many of its distinct addresses other accounts imported, and `shared_account_id` the account with most of them; no addresses are shown. |
| `status` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `mailchimp` | [AdminMailchimpSignals](#schema-adminmailchimpsignals) or null | yes | For a Mailchimp import, what its preview showed, to judge it by; null for any other import, and for a Mailchimp import confirmed before these were kept. They add no hold of their own. |

<a id="schema-adminmailchimpsignals"></a>

### AdminMailchimpSignals

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `source` | string: one of `file`, `oauth` | yes | `file` for an uploaded export, `oauth` for one fetched from a connected Mailchimp account. |
| `file_name` | string or null | yes |  |
| `audiences` | array of object | yes |  |
| `by_status` | [MailchimpStatusCounts](#schema-mailchimpstatuscounts) | yes |  |
| `members` | integer | yes | Every audience's members, of every status. |
| `cleaned_share` | number | yes | Cleaned members as a share of `members`, from 0 to 1. |
| `unsubscribed_share` | number | yes | Unsubscribed members as a share of `members`, from 0 to 1. |
| `with_optin_time` | integer | yes | Subscribed members with a Mailchimp opt-in time. |
| `optin_share` | number | yes | `with_optin_time` as a share of the subscribed members, from 0 to 1. |
| `newest_optin` | string (date-time) or null | yes |  |

<a id="schema-adminlivecampaign"></a>

### AdminLiveCampaign

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `name` | string | yes |  |
| `status` | string | yes |  |
| `send_at` | string (date-time) or null | yes |  |
| `recipients` | integer | yes |  |
| `rates` | [AdminRates](#schema-adminrates) | yes |  |

<a id="schema-adminaccount"></a>

### AdminAccount

Type: [AdminAccountSummary](#schema-adminaccountsummary) and object

<a id="schema-adminthrottle"></a>

### AdminThrottle

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | yes |  |
| `campaign_id` | string (uuid) or null | yes |  |
| `reason` | string | yes |  |
| `created_at` | string (date-time) | yes |  |
| `until` | string (date-time) | yes | When it lifts, or lifted. |

<a id="schema-creditgrant"></a>

### CreditGrant

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `account_id` | string (uuid) | yes |  |
| `amount` | integer | yes |  |
| `expires_at` | string (date-time) | yes |  |
| `credit_balance` | integer | yes |  |

<a id="schema-approvedimport"></a>

### ApprovedImport

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | string (uuid) | yes |  |
| `account_id` | string (uuid) | yes |  |
| `contacts_released` | integer | yes | How many of its contacts can now be mailed. |

<a id="schema-adminaction"></a>

### AdminAction

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `id` | integer | yes |  |
| `actor` | string | yes | The admin's address, `mailgoosed` (the server's command line) or `automatic`. |
| `action` | string: one of `grant_admin`, `revoke_admin`, `pause`, `unpause`, `auto_pause`, `stop_campaign`, `approve_import`, `grant_credits`, `throttle`, `suspend`, `unsuspend`, `auto_suspend`, `approve_signup`, `reject_signup`, `allow_full_sending`, `set_test_mode`, `grant_tester`, `revoke_tester` | yes |  |
| `account_id` | string (uuid) or null | yes |  |
| `target_id` | string or null | yes | The campaign, import or user acted on. |
| `reason` | string | yes |  |
| `details` | object | yes |  |
| `created_at` | string (date-time) | yes |  |

<a id="schema-adminactionlist"></a>

### AdminActionList

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `data` | array of [AdminAction](#schema-adminaction) | yes |  |
| `next_cursor` | string or null | yes |  |
