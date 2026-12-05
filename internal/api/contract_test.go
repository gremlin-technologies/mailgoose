package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"

	"github.com/gremlin-technologies/mailgoose/internal/policy"
)

// specPath is the API contract, relative to this package.
const specPath = "../../api/openapi.yaml"

// contractCase is one request against a test server, expected to get one of
// the responses the spec documents.
type contractCase struct {
	name   string
	server func(t *testing.T) *Server
	// before, if set, sends requests through the same handler first, for
	// cases such as rate limiting that need earlier requests.
	before func(t *testing.T, h http.Handler)
	req    func(t *testing.T) *http.Request
	status int
}

// contractCases lists, for every operationId in the spec, requests that
// exercise each response the operation documents. TestContract fails when an
// operation has no entry here, when an entry leaves a documented status code
// untested, when the request reaches no handler, and when a response doesn't
// match the spec. Add an entry with every new operation.
var contractCases = map[string][]contractCase{
	"getHealth": {
		{name: "up", server: serverWith(nil), req: request(http.MethodGet, "/healthz"), status: http.StatusOK},
	},
	"getReadiness": {
		{name: "database up", server: serverWith(pinger{}), req: request(http.MethodGet, "/readyz"), status: http.StatusOK},
		{name: "database down", server: serverWith(pinger{err: errors.New("down")}), req: request(http.MethodGet, "/readyz"), status: http.StatusServiceUnavailable},
		{name: "no database", server: serverWith(nil), req: request(http.MethodGet, "/readyz"), status: http.StatusServiceUnavailable},
	},
	"createSignup": {
		{name: "new address", server: authServer, req: jsonRequest(http.MethodPost, "/v1/signup", signupBody), status: http.StatusAccepted},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/signup", `{"email":`), status: http.StatusBadRequest},
		{name: "terms not accepted", server: authServer, req: jsonRequest(http.MethodPost, "/v1/signup", `{"email":"pat@example.com","account_name":"Pat","accepted_terms":false}`), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: rateLimitedAuthServer, before: send(jsonRequest(http.MethodPost, "/v1/signup", signupBody)),
			req: jsonRequest(http.MethodPost, "/v1/signup", signupBody), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: jsonRequest(http.MethodPost, "/v1/signup", signupBody), status: http.StatusServiceUnavailable},
	},
	"createSession": {
		{name: "right code", server: authServer, before: signedUp, req: sessionRequest(""), status: http.StatusCreated},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/sessions", `[]`), status: http.StatusBadRequest},
		{name: "wrong code", server: authServer, before: signedUp, req: sessionRequest("wrong"), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: rateLimitedAuthServer, before: send(sessionRequest("wrong")),
			req: sessionRequest("wrong"), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: sessionRequest("wrong"), status: http.StatusServiceUnavailable},
	},
	"createCliToken": {
		{name: "right code", server: authServer, before: signedUp, req: cliTokenRequest(""), status: http.StatusCreated},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/cli-tokens", `[]`), status: http.StatusBadRequest},
		{name: "wrong code", server: authServer, before: signedUp, req: cliTokenRequest("wrong"), status: http.StatusUnprocessableEntity},
		{name: "suspended account", server: authServer, before: suspendedSignup, req: cliTokenRequest(""), status: http.StatusForbidden},
		{name: "rate limited", server: rateLimitedAuthServer, before: send(cliTokenRequest("wrong")),
			req: cliTokenRequest("wrong"), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: cliTokenRequest("wrong"), status: http.StatusServiceUnavailable},
	},
	"listApiKeys": {
		{name: "full key", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/api-keys?limit=10")), status: http.StatusOK},
		{name: "bad limit", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/api-keys?limit=0")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/api-keys"), status: http.StatusUnauthorized},
		{name: "unknown key", server: authServer, req: bearer(request(http.MethodGet, "/v1/api-keys")), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/api-keys")), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/api-keys"))),
			req: bearer(request(http.MethodGet, "/v1/api-keys")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/api-keys")), status: http.StatusServiceUnavailable},
	},
	"createApiKey": {
		{name: "full key", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", `{"name":`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody)), status: http.StatusForbidden},
		{name: "bad scope", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", `{"name":"x","scope":"admin"}`)), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/api-keys", createKeyBody)), status: http.StatusServiceUnavailable},
	},
	"revokeApiKey": {
		{name: "own key", server: fullKey(authServer), req: bearer(ownKeyPath), status: http.StatusNoContent},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/api-keys/nope")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodDelete, "/v1/api-keys/"+noSuchID), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(ownKeyPath), status: http.StatusForbidden},
		{name: "no such key", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/api-keys/"+noSuchID)), status: http.StatusNotFound},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodDelete, "/v1/api-keys/"+noSuchID))),
			req: bearer(request(http.MethodDelete, "/v1/api-keys/"+noSuchID)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodDelete, "/v1/api-keys/"+noSuchID)), status: http.StatusServiceUnavailable},
	},
	"getAccount": {
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/account")), status: http.StatusOK},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/account"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/account"))),
			req: bearer(request(http.MethodGet, "/v1/account")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/account")), status: http.StatusServiceUnavailable},
	},
	"updateAccount": {
		{name: "full update", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/account", accountUpdate)), status: http.StatusOK},
		{name: "clear a field", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/account", `{"postal_address":null}`)), status: http.StatusOK},
		{name: "empty", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/account", `{}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPatch, "/v1/account", accountUpdate), status: http.StatusUnauthorized},
		{name: "bad time zone", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/account", `{"time_zone":"Mars/Olympus"}`)), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(jsonRequest(http.MethodPatch, "/v1/account", accountUpdate))),
			req: bearer(jsonRequest(http.MethodPatch, "/v1/account", accountUpdate)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPatch, "/v1/account", accountUpdate)), status: http.StatusServiceUnavailable},
	},
	"deleteAccount": {
		{name: "deleted", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/account?confirm=Test")), status: http.StatusNoContent},
		{name: "no confirm", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/account")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodDelete, "/v1/account?confirm=Test"), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodDelete, "/v1/account?confirm=Test")), status: http.StatusForbidden},
		{name: "wrong name", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/account?confirm=Nope")), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodDelete, "/v1/account?confirm=Nope"))),
			req: bearer(request(http.MethodDelete, "/v1/account?confirm=Test")), status: http.StatusTooManyRequests},
		{name: "stripe down", server: paidAccount(fullKey(stripeRefuses(authServer))), req: bearer(request(http.MethodDelete, "/v1/account?confirm=Test")), status: http.StatusBadGateway},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodDelete, "/v1/account?confirm=Test")), status: http.StatusServiceUnavailable},
	},
	"acceptTerms": {
		{name: "accepted", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", `{"version":1}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody)), status: http.StatusForbidden},
		{name: "old version", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", `{"version":"2000-01-01"}`)), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/account/terms", acceptTermsBody)), status: http.StatusServiceUnavailable},
	},
	"listTags": {
		{name: "listed", server: draftKey(authServer), before: addedTag, req: bearer(request(http.MethodGet, "/v1/tags?name=VIP&limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/tags?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/tags"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(request(http.MethodGet, "/v1/tags")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/tags")), status: http.StatusServiceUnavailable},
	},
	"createTag": {
		{name: "created", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"vip"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "exists", server: fullKey(authServer), before: addedTag, req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"VIP"}`)), status: http.StatusConflict},
		{name: "bad name", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"a,b"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/tags", `{"name":"vip"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"vip"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"vip"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"vip"}`)), status: http.StatusServiceUnavailable},
	},
	"renameTag": {
		{name: "renamed", server: draftKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPatch, "", `{"name":"gold"}`)), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/tags/vip", `{"name":"gold"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(tagPath(http.MethodPatch, "", `{"name":"gold"}`)), status: http.StatusNotFound},
		{name: "name taken", server: fullKey(authServer), before: then(addedTag, send(bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"gold"}`)))),
			req: bearer(tagPath(http.MethodPatch, "", `{"name":"Gold"}`)), status: http.StatusConflict},
		{name: "bad name", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPatch, "", `{"name":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: tagPath(http.MethodPatch, "", `{"name":"gold"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(tagPath(http.MethodPatch, "", `{"name":"gold"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(tagPath(http.MethodPatch, "", `{"name":"gold"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(tagPath(http.MethodPatch, "", `{"name":"gold"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteTag": {
		{name: "deleted", server: draftKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodDelete, "", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/tags/vip")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(tagPath(http.MethodDelete, "", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: tagPath(http.MethodDelete, "", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(tagPath(http.MethodDelete, "", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(tagPath(http.MethodDelete, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(tagPath(http.MethodDelete, "", "")), status: http.StatusServiceUnavailable},
	},
	"tagContacts": {
		{name: "by filter", server: draftKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts", `{"filter":{"status":"subscribed"}}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts", `{"contact_ids":"x"}`)), status: http.StatusBadRequest},
		{name: "unknown tag", server: fullKey(authServer), req: bearer(tagPath(http.MethodPost, "/contacts", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusNotFound},
		{name: "no selection", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts", `{}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: tagPath(http.MethodPost, "/contacts", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(tagPath(http.MethodPost, "/contacts", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(tagPath(http.MethodPost, "/contacts", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(tagPath(http.MethodPost, "/contacts", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusServiceUnavailable},
	},
	"untagContacts": {
		{name: "by filter", server: draftKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{"filter":{"status":"subscribed"}}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":"x"}`)), status: http.StatusBadRequest},
		{name: "unknown tag", server: fullKey(authServer), req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusNotFound},
		{name: "no selection", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(tagPath(http.MethodPost, "/contacts/remove", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusServiceUnavailable},
	},
	"previewTagChange": {
		{name: "by ids", server: draftKey(authServer), before: activeAutomation, req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusOK},
		{name: "by filter", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"remove","filter":{"status":"subscribed"}}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":"x"}`)), status: http.StatusBadRequest},
		{name: "unknown tag", server: fullKey(authServer), req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusNotFound},
		{name: "no change", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusUnprocessableEntity},
		{name: "no selection", server: fullKey(authServer), before: addedTag, req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/tags"))), req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(tagPath(http.MethodPost, "/contacts/preview", `{"change":"add","contact_ids":["00000000-0000-4000-8000-000000000000"]}`)), status: http.StatusServiceUnavailable},
	},
	"listContactFields": {
		{name: "listed", server: draftKey(authServer), before: addedField, req: bearer(request(http.MethodGet, "/v1/contact-fields?limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contact-fields?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/contact-fields"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contact-fields"))),
			req: bearer(request(http.MethodGet, "/v1/contact-fields")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/contact-fields")), status: http.StatusServiceUnavailable},
	},
	"createContactField": {
		{name: "created", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "exists", server: fullKey(authServer), before: addedField, req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"company"}`)), status: http.StatusConflict},
		{name: "reserved name", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Email"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn,
			req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contact-fields"))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`)), status: http.StatusServiceUnavailable},
	},
	"renameContactField": {
		{name: "renamed", server: draftKey(authServer), before: addedField, req: bearer(fieldPath(http.MethodPatch, `{"name":"Employer"}`)), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/contact-fields/company", `{"name":"Employer"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(fieldPath(http.MethodPatch, `{"name":"Employer"}`)), status: http.StatusNotFound},
		{name: "name taken", server: fullKey(authServer), before: then(addedField, send(bearer(jsonRequest(http.MethodPost, "/v1/contact-fields", `{"name":"Employer"}`)))),
			req: bearer(fieldPath(http.MethodPatch, `{"name":"employer"}`)), status: http.StatusConflict},
		{name: "bad name", server: fullKey(authServer), before: addedField, req: bearer(fieldPath(http.MethodPatch, `{"name":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: fieldPath(http.MethodPatch, `{"name":"Employer"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(fieldPath(http.MethodPatch, `{"name":"Employer"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contact-fields"))),
			req: bearer(fieldPath(http.MethodPatch, `{"name":"Employer"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(fieldPath(http.MethodPatch, `{"name":"Employer"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteContactField": {
		{name: "deleted", server: draftKey(authServer), before: addedField, req: bearer(fieldPath(http.MethodDelete, "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/contact-fields/company")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(fieldPath(http.MethodDelete, "")), status: http.StatusNotFound},
		{name: "in use", server: fullKey(authServer), before: usedField, req: bearer(fieldPath(http.MethodDelete, "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: fieldPath(http.MethodDelete, ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(fieldPath(http.MethodDelete, ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contact-fields"))),
			req: bearer(fieldPath(http.MethodDelete, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(fieldPath(http.MethodDelete, "")), status: http.StatusServiceUnavailable},
	},
	"listSegments": {
		{name: "listed", server: draftKey(authServer), before: addedSegment, req: bearer(request(http.MethodGet, "/v1/segments?name=vips&limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/segments?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/segments"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))), req: bearer(request(http.MethodGet, "/v1/segments")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/segments")), status: http.StatusServiceUnavailable},
	},
	"createSegment": {
		{name: "created", server: draftKey(authServer), before: addedTag,
			req: bearer(withTag(http.MethodPost, "/v1/segments", `{"name":"VIPs","conditions":{"tag_ids":["TAG"],"never_clicked":true}}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "exists", server: fullKey(authServer), before: addedSegment,
			req: bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"vips","conditions":{"never_opened":true}}`)), status: http.StatusConflict},
		{name: "no conditions", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"All","conditions":{}}`)), status: http.StatusUnprocessableEntity},
		{name: "unknown tag", server: fullKey(authServer),
			req: bearer(withTag(http.MethodPost, "/v1/segments", `{"name":"VIPs","conditions":{"tag_ids":["TAG"]}}`)), status: http.StatusUnprocessableEntity},
		{name: "untracked campaign", server: fullKey(authServer), before: untrackedCampaign,
			req: bearer(segmentByCampaign(http.MethodPost, "/v1/segments", "opened")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/segments", `{"name":"Cold","conditions":{"never_opened":true}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn,
			req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"Cold","conditions":{"never_opened":true}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"Cold","conditions":{"never_opened":true}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"Cold","conditions":{"never_opened":true}}`)), status: http.StatusServiceUnavailable},
	},
	"getSegment": {
		{name: "found", server: draftKey(authServer), before: addedSegment, req: bearer(segmentPath(http.MethodGet, "", "")), status: http.StatusOK},
		{name: "invalid but found", server: fullKey(authServer), before: brokenSegment, req: bearer(segmentPath(http.MethodGet, "", "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(segmentPath(http.MethodGet, "", "")), status: http.StatusNotFound},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/segments/vips")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: segmentPath(http.MethodGet, "", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))), req: bearer(segmentPath(http.MethodGet, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(segmentPath(http.MethodGet, "", "")), status: http.StatusServiceUnavailable},
	},
	"updateSegment": {
		{name: "updated", server: draftKey(authServer), before: addedSegment,
			req: bearer(segmentPath(http.MethodPatch, "", `{"name":"Gold","conditions":{"tag_ids":["TAG"],"opened_within_days":30}}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedSegment, req: bearer(segmentPath(http.MethodPatch, "", `{"conditions":[]}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(segmentPath(http.MethodPatch, "", `{"name":"Gold"}`)), status: http.StatusNotFound},
		{name: "name taken", server: fullKey(authServer),
			before: then(addedSegment, send(bearer(jsonRequest(http.MethodPost, "/v1/segments", `{"name":"Gold","conditions":{"never_opened":true}}`)))),
			req:    bearer(segmentPath(http.MethodPatch, "", `{"name":"gold"}`)), status: http.StatusConflict},
		{name: "bad conditions", server: fullKey(authServer), before: addedSegment,
			req: bearer(segmentPath(http.MethodPatch, "", `{"conditions":{"clicked_within_days":0}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: segmentPath(http.MethodPatch, "", `{"name":"Gold"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(segmentPath(http.MethodPatch, "", `{"name":"Gold"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))), req: bearer(segmentPath(http.MethodPatch, "", `{"name":"Gold"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(segmentPath(http.MethodPatch, "", `{"name":"Gold"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteSegment": {
		{name: "deleted", server: draftKey(authServer), before: addedSegment, req: bearer(segmentPath(http.MethodDelete, "", "")), status: http.StatusNoContent},
		{name: "unknown", server: fullKey(authServer), req: bearer(segmentPath(http.MethodDelete, "", "")), status: http.StatusNotFound},
		{name: "in use", server: fullKey(authServer), before: usedSegment, req: bearer(segmentPath(http.MethodDelete, "", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: segmentPath(http.MethodDelete, "", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(segmentPath(http.MethodDelete, "", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))), req: bearer(segmentPath(http.MethodDelete, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(segmentPath(http.MethodDelete, "", "")), status: http.StatusServiceUnavailable},
	},
	"listAutomations": {
		{name: "listed", server: draftKey(authServer), before: addedAutomation, req: bearer(request(http.MethodGet, "/v1/automations?name=welcome&limit=5")), status: http.StatusOK},
		{name: "active listed", server: fullKey(authServer), before: activeAutomation, req: bearer(request(http.MethodGet, "/v1/automations")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/automations?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/automations"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(request(http.MethodGet, "/v1/automations")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/automations")), status: http.StatusServiceUnavailable},
	},
	"createAutomation": {
		{name: "created", server: draftKey(authServer), before: addedTag,
			req: bearer(withTag(http.MethodPost, "/v1/automations", `{"name":"Welcome","trigger":{"type":"tag_added","tag_id":"TAG"},"reentry":true}`)), status: http.StatusCreated},
		{name: "created without a trigger", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`)), status: http.StatusCreated},
		{name: "created for any form", server: fullKey(authServer),
			req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome","trigger":{"type":"signed_up"}}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "exists", server: fullKey(authServer), before: addedAutomation, req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"welcome"}`)), status: http.StatusConflict},
		{name: "malformed trigger", server: fullKey(authServer),
			req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome","trigger":{"type":"tag_added","form_id":null}}`)), status: http.StatusUnprocessableEntity},
		{name: "unknown tag", server: fullKey(authServer),
			req: bearer(withTag(http.MethodPost, "/v1/automations", `{"name":"Welcome","trigger":{"type":"tag_added","tag_id":"TAG"}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn,
			req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`)), status: http.StatusServiceUnavailable},
	},
	"getAutomation": {
		{name: "found", server: draftKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodGet, "")), status: http.StatusOK},
		{name: "active", server: fullKey(authServer), before: activeAutomation, req: bearer(automationPath(http.MethodGet, "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationPath(http.MethodGet, "")), status: http.StatusNotFound},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/automations/welcome")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: automationPath(http.MethodGet, ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationPath(http.MethodGet, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationPath(http.MethodGet, "")), status: http.StatusServiceUnavailable},
	},
	"updateAutomation": {
		{name: "renamed", server: draftKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodPatch, `{"name":"Welcome series"}`)), status: http.StatusOK},
		{name: "trigger and reentry", server: fullKey(authServer), before: addedAutomation,
			req: bearer(automationPath(http.MethodPatch, `{"trigger":{"type":"tag_removed","tag_id":"TAG"},"reentry":true}`)), status: http.StatusOK},
		{name: "trigger cleared", server: fullKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodPatch, `{"trigger":null}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodPatch, `{"name":1}`)), status: http.StatusBadRequest},
		{name: "nothing to change", server: fullKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodPatch, `{}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationPath(http.MethodPatch, `{"name":"Gold"}`)), status: http.StatusNotFound},
		{name: "name taken", server: fullKey(authServer),
			before: then(addedAutomation, send(bearer(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Gold"}`)))),
			req:    bearer(automationPath(http.MethodPatch, `{"name":"gold"}`)), status: http.StatusConflict},
		{name: "malformed trigger", server: fullKey(authServer), before: addedAutomation,
			req: bearer(automationPath(http.MethodPatch, `{"trigger":{"type":"tag_added","tag_id":"vip"}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: automationPath(http.MethodPatch, `{"name":"Gold"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationPath(http.MethodPatch, `{"name":"Gold"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))),
			req: bearer(automationPath(http.MethodPatch, `{"name":"Gold"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationPath(http.MethodPatch, `{"name":"Gold"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteAutomation": {
		{name: "deleted", server: draftKey(authServer), before: addedAutomation, req: bearer(automationPath(http.MethodDelete, "")), status: http.StatusNoContent},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationPath(http.MethodDelete, "")), status: http.StatusNotFound},
		{name: "active", server: fullKey(authServer), before: activeAutomation, req: bearer(automationPath(http.MethodDelete, "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: automationPath(http.MethodDelete, ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationPath(http.MethodDelete, ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationPath(http.MethodDelete, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationPath(http.MethodDelete, "")), status: http.StatusServiceUnavailable},
	},
	"activateAutomation": {
		{name: "turned on", server: fullKey(authServer), before: summarizedAutomation, req: bearer(confirmedAutomation("activate")), status: http.StatusOK},
		{name: "needs confirming", server: fullKey(authServer), before: readyAutomation, req: bearer(automationAction("activate", "")), status: http.StatusConflict},
		{name: "already on", server: fullKey(authServer), before: liveAutomation, req: bearer(automationAction("activate", "")), status: http.StatusConflict},
		{name: "not ready", server: fullKey(authServer), before: emailInAutomation, req: bearer(automationAction("activate", "")), status: http.StatusUnprocessableEntity},
		{name: "wrong code", server: fullKey(authServer), before: summarizedAutomation, req: bearer(automationAction("activate", `{"confirm":"WRNG-CODE"}`)), status: http.StatusUnprocessableEntity},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("activate", "")), status: http.StatusNotFound},
		{name: "malformed", server: fullKey(authServer), before: readyAutomation, req: bearer(automationAction("activate", `{"confirm":1}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: automationAction("activate", ""), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(automationAction("activate", "")), status: http.StatusForbidden},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("activate", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationAction("activate", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("activate", "")), status: http.StatusServiceUnavailable},
	},
	"publishAutomation": {
		{name: "published", server: fullKey(authServer), before: changedSummarized, req: bearer(confirmedAutomation("publish")), status: http.StatusOK},
		{name: "needs confirming", server: fullKey(authServer), before: changedAutomation, req: bearer(automationAction("publish", "")), status: http.StatusConflict},
		{name: "no changes", server: fullKey(authServer), before: liveAutomation, req: bearer(automationAction("publish", "")), status: http.StatusConflict},
		{name: "not ready", server: fullKey(authServer), before: brokenAutomation, req: bearer(automationAction("publish", "")), status: http.StatusUnprocessableEntity},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("publish", "")), status: http.StatusNotFound},
		{name: "malformed", server: fullKey(authServer), before: readyAutomation, req: bearer(automationAction("publish", `{"confirm":1}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: automationAction("publish", ""), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(automationAction("publish", "")), status: http.StatusForbidden},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("publish", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationAction("publish", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("publish", "")), status: http.StatusServiceUnavailable},
	},
	"resumeAutomation": {
		{name: "resumed", server: fullKey(authServer), before: pausedAutomation, req: bearer(automationAction("resume", "")), status: http.StatusOK},
		{name: "changes need confirming", server: fullKey(authServer), before: pausedChanged, req: bearer(automationAction("resume", "")), status: http.StatusConflict},
		{name: "not ready", server: fullKey(authServer), before: pausedBroken, req: bearer(automationAction("resume", "")), status: http.StatusUnprocessableEntity},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("resume", "")), status: http.StatusNotFound},
		{name: "malformed", server: fullKey(authServer), before: readyAutomation, req: bearer(automationAction("resume", `{"confirm":1}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: automationAction("resume", ""), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(automationAction("resume", "")), status: http.StatusForbidden},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("resume", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationAction("resume", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("resume", "")), status: http.StatusServiceUnavailable},
	},
	"pauseAutomation": {
		{name: "paused", server: fullKey(authServer), before: liveAutomation, req: bearer(automationAction("pause", "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("pause", "")), status: http.StatusNotFound},
		{name: "a draft", server: fullKey(authServer), before: addedAutomation, req: bearer(automationAction("pause", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: automationAction("pause", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("pause", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationAction("pause", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("pause", "")), status: http.StatusServiceUnavailable},
	},
	"testAutomation": {
		{name: "sent", server: draftKey(authServer), before: readyAutomation, req: bearer(automationAction("test", "")), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: readyAutomation, req: bearer(automationAction("test", `{"to":["pat@example.com"]}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("test", "")), status: http.StatusNotFound},
		{name: "no send steps", server: fullKey(authServer), before: addedAutomation, req: bearer(automationAction("test", "")), status: http.StatusUnprocessableEntity},
		{name: "over the day's tests", server: fullKey(authServer), before: automationTestsUsedUp, req: bearer(automationAction("test", "")), status: http.StatusTooManyRequests},
		{name: "provider down", server: fullKey(authServer), before: automationMailDown, req: bearer(automationAction("test", "")), status: http.StatusBadGateway},
		{name: "no credentials", server: authServer, req: automationAction("test", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("test", ""))), status: http.StatusForbidden},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("test", "")), status: http.StatusServiceUnavailable},
	},
	"getAutomationReport": {
		{name: "found", server: draftKey(authServer), before: runningAutomation, req: bearer(automationSubPath(http.MethodGet, "/report", "")), status: http.StatusOK},
		{name: "with send steps", server: fullKey(authServer), before: liveAutomation, req: bearer(automationSubPath(http.MethodGet, "/report", "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationSubPath(http.MethodGet, "/report", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodGet, "/report", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodGet, "/report", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodGet, "/report", "")), status: http.StatusServiceUnavailable},
	},
	"listAutomationRuns": {
		{name: "listed", server: draftKey(authServer), before: runningAutomation, req: bearer(automationSubPath(http.MethodGet, "/runs?status=active&limit=5", "")), status: http.StatusOK},
		{name: "bad status", server: fullKey(authServer), before: addedAutomation, req: bearer(automationSubPath(http.MethodGet, "/runs?status=done", "")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationSubPath(http.MethodGet, "/runs", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodGet, "/runs", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodGet, "/runs", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodGet, "/runs", "")), status: http.StatusServiceUnavailable},
	},
	"removeAutomationRun": {
		{name: "removed", server: fullKey(authServer), before: runningAutomation, req: bearer(runPath(http.MethodDelete)), status: http.StatusOK},
		{name: "bad run id", server: fullKey(authServer), before: addedAutomation, req: bearer(automationSubPath(http.MethodDelete, "/runs/first", "")), status: http.StatusBadRequest},
		{name: "unknown run", server: fullKey(authServer), before: addedAutomation, req: bearer(runPath(http.MethodDelete)), status: http.StatusNotFound},
		{name: "ended", server: fullKey(authServer), before: completedRun, req: bearer(runPath(http.MethodDelete)), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: runPath(http.MethodDelete), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(runPath(http.MethodDelete)), status: http.StatusForbidden},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(runPath(http.MethodDelete))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(runPath(http.MethodDelete)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(runPath(http.MethodDelete)), status: http.StatusServiceUnavailable},
	},
	"discardAutomationChanges": {
		{name: "discarded", server: fullKey(authServer), before: changedAutomation, req: bearer(automationAction("discard-changes", "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationAction("discard-changes", "")), status: http.StatusNotFound},
		{name: "a draft", server: fullKey(authServer), before: addedAutomation, req: bearer(automationAction("discard-changes", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: automationAction("discard-changes", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationAction("discard-changes", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationAction("discard-changes", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationAction("discard-changes", "")), status: http.StatusServiceUnavailable},
	},
	"getAutomationDefinition": {
		{name: "exported", server: draftKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodGet, "/definition", "")), status: http.StatusOK},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationSubPath(http.MethodGet, "/definition", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodGet, "/definition", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodGet, "/definition", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodGet, "/definition", "")), status: http.StatusServiceUnavailable},
	},
	"replaceAutomationDefinition": {
		{name: "replaced", server: draftKey(authServer), before: addedAutomation, req: bearer(automationSubPath(http.MethodPut, "/definition", steppedDraft)), status: http.StatusOK},
		{name: "no draft_version", server: fullKey(authServer), before: addedAutomation, req: bearer(automationSubPath(http.MethodPut, "/definition", `{"definition":{"steps":[]}}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationSubPath(http.MethodPut, "/definition", steppedDraft)), status: http.StatusNotFound},
		{name: "stale draft_version", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPut, "/definition", steppedDraft)), status: http.StatusConflict},
		{name: "malformed", server: fullKey(authServer), before: addedAutomation,
			req: bearer(automationSubPath(http.MethodPut, "/definition", `{"draft_version":1,"definition":{"steps":[{"type":"branch"},{"type":"wait"}]}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodPut, "/definition", steppedDraft), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationSubPath(http.MethodPut, "/definition", steppedDraft))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodPut, "/definition", steppedDraft)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodPut, "/definition", steppedDraft)), status: http.StatusServiceUnavailable},
	},
	"addAutomationStep": {
		{name: "added", server: draftKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1},"path":"trigger"}`)), status: http.StatusCreated},
		{name: "on a yes path", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"send_email"},"path":"st_bbbbbb:yes"}`)), status: http.StatusCreated},
		{name: "no step", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1}}`)), status: http.StatusNotFound},
		{name: "stale draft_version", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":1,"step":{"type":"wait"}}`)), status: http.StatusConflict},
		{name: "after an if/else", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait"},"after":"st_bbbbbb"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodPost, "/steps", `{"draft_version":2,"step":{"type":"wait","amount":1}}`)), status: http.StatusServiceUnavailable},
	},
	"updateAutomationStep": {
		{name: "updated", server: draftKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"amount":3}}`)), status: http.StatusOK},
		{name: "condition", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPatch, "/steps/st_bbbbbb", `{"draft_version":2,"fields":{"condition":{"type":"field_set","field_id":null}}}`)), status: http.StatusOK},
		{name: "no fields", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2}`)), status: http.StatusBadRequest},
		{name: "unknown step", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPatch, "/steps/st_zzzzzz", `{"draft_version":2,"fields":{"amount":3}}`)), status: http.StatusNotFound},
		{name: "stale draft_version", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":1,"fields":{"amount":3}}`)), status: http.StatusConflict},
		{name: "type changed", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"type":"add_tag"}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"amount":3}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"amount":3}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"amount":3}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodPatch, "/steps/st_aaaaaa", `{"draft_version":2,"fields":{"amount":3}}`)), status: http.StatusServiceUnavailable},
	},
	"removeAutomationStep": {
		{name: "removed", server: draftKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodDelete, "/steps/st_bbbbbb?draft_version=2", "")), status: http.StatusOK},
		{name: "no draft_version", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodDelete, "/steps/st_aaaaaa", "")), status: http.StatusBadRequest},
		{name: "unknown step", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodDelete, "/steps/st_zzzzzz?draft_version=2", "")), status: http.StatusNotFound},
		{name: "stale draft_version", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodDelete, "/steps/st_aaaaaa?draft_version=1", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodDelete, "/steps/st_bbbbbb?draft_version=2", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationSubPath(http.MethodDelete, "/steps/st_bbbbbb?draft_version=2", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodDelete, "/steps/st_bbbbbb?draft_version=2", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodDelete, "/steps/st_bbbbbb?draft_version=2", "")), status: http.StatusServiceUnavailable},
	},
	"moveAutomationStep": {
		{name: "moved", server: draftKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":2,"path":"trigger"}`)), status: http.StatusOK},
		{name: "no draft_version", server: fullKey(authServer), before: steppedAutomation, req: bearer(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"path":"trigger"}`)), status: http.StatusBadRequest},
		{name: "unknown step", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps/st_zzzzzz/move", `{"draft_version":2,"path":"trigger"}`)), status: http.StatusNotFound},
		{name: "stale draft_version", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":1,"path":"trigger"}`)), status: http.StatusConflict},
		{name: "across an if/else", server: fullKey(authServer), before: steppedAutomation,
			req: bearer(automationSubPath(http.MethodPost, "/steps/st_cccccc/move", `{"draft_version":2,"after":"st_aaaaaa"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":2,"path":"trigger"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":2,"path":"trigger"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/automations"))), req: bearer(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":2,"path":"trigger"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(automationSubPath(http.MethodPost, "/steps/st_aaaaaa/move", `{"draft_version":2,"path":"trigger"}`)), status: http.StatusServiceUnavailable},
	},
	"listSegmentContacts": {
		{name: "listed", server: draftKey(authServer), before: addedSegment, req: bearer(segmentPath(http.MethodGet, "/contacts?limit=10", "")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), before: addedSegment, req: bearer(segmentPath(http.MethodGet, "/contacts?cursor="+EncodeCursor("x"), "")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(segmentPath(http.MethodGet, "/contacts", "")), status: http.StatusNotFound},
		{name: "invalid", server: fullKey(authServer), before: brokenSegment, req: bearer(segmentPath(http.MethodGet, "/contacts", "")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: segmentPath(http.MethodGet, "/contacts", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/segments"))), req: bearer(segmentPath(http.MethodGet, "/contacts", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(segmentPath(http.MethodGet, "/contacts", "")), status: http.StatusServiceUnavailable},
	},
	"listContacts": {
		{name: "by engagement", server: draftKey(authServer), before: addedCampaign,
			req: bearer(contactsByCampaign("/v1/contacts", "opened", "&never_clicked=true&opened_within_days=30")), status: http.StatusOK},
		{name: "bad engagement filter", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts?opened_within_days=400")), status: http.StatusBadRequest},
		{name: "unknown campaign", server: fullKey(authServer), req: bearer(contactsByCampaign("/v1/contacts", "clicked", "")), status: http.StatusUnprocessableEntity},
		{name: "untracked campaign", server: fullKey(authServer), before: untrackedCampaign, req: bearer(contactsByCampaign("/v1/contacts", "not_opened", "")), status: http.StatusUnprocessableEntity},
		{name: "archived campaign", server: fullKey(authServer), before: archivedCampaign, req: bearer(contactsByCampaign("/v1/contacts", "opened", "")), status: http.StatusGone},
		{name: "filtered", server: draftKey(authServer), before: addedContact,
			req: bearer(request(http.MethodGet, "/v1/contacts?email=pat&name=x&status=subscribed&limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/contacts"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(request(http.MethodGet, "/v1/contacts")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/contacts")), status: http.StatusServiceUnavailable},
	},
	"countContacts": {
		{name: "counted", server: draftKey(authServer), before: addedCampaign,
			req: bearer(contactsByCampaign("/v1/contacts/count", "not_clicked", "&status=subscribed&never_opened=true")), status: http.StatusOK},
		{name: "bad filter", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts/count?clicked=spring")), status: http.StatusBadRequest},
		{name: "unknown campaign", server: fullKey(authServer), req: bearer(contactsByCampaign("/v1/contacts/count", "opened", "")), status: http.StatusUnprocessableEntity},
		{name: "archived campaign", server: fullKey(authServer), before: archivedCampaign, req: bearer(contactsByCampaign("/v1/contacts/count", "clicked", "")), status: http.StatusGone},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/contacts/count"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(request(http.MethodGet, "/v1/contacts/count")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/contacts/count")), status: http.StatusServiceUnavailable},
	},
	"exportContacts": {
		{name: "by engagement", server: draftKey(authServer), before: addedCampaign,
			req: bearer(contactsByCampaign("/v1/contacts/export", "opened", "&never_clicked=true&opened_within_days=30")), status: http.StatusOK},
		{name: "bad engagement filter", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts/export?opened_within_days=400")), status: http.StatusBadRequest},
		{name: "unknown campaign", server: fullKey(authServer), req: bearer(contactsByCampaign("/v1/contacts/export", "clicked", "")), status: http.StatusUnprocessableEntity},
		{name: "untracked campaign", server: fullKey(authServer), before: untrackedCampaign, req: bearer(contactsByCampaign("/v1/contacts/export", "not_opened", "")), status: http.StatusUnprocessableEntity},
		{name: "archived campaign", server: fullKey(authServer), before: archivedCampaign, req: bearer(contactsByCampaign("/v1/contacts/export", "opened", "")), status: http.StatusGone},
		{name: "exported", server: draftKey(authServer), before: addedContact,
			req: bearer(request(http.MethodGet, "/v1/contacts/export?status=subscribed")), status: http.StatusOK},
		{name: "bad tag", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts/export?tag_id=vip")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/contacts/export"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(request(http.MethodGet, "/v1/contacts/export")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/contacts/export")), status: http.StatusServiceUnavailable},
	},
	"getContactData": {
		{name: "found", server: fullKey(authServer), before: addedContact, req: bearer(contactPathSuffix(http.MethodGet, "/data", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts/pat@example.com/data")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(contactPathSuffix(http.MethodGet, "/data", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: contactPathSuffix(http.MethodGet, "/data", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(contactPathSuffix(http.MethodGet, "/data", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(contactPathSuffix(http.MethodGet, "/data", "")), status: http.StatusServiceUnavailable},
	},
	"createContact": {
		{name: "created", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat@example.com","first_name":"Pat"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":1}`)), status: http.StatusBadRequest},
		{name: "already added", server: fullKey(authServer), before: addedContact,
			req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"PAT@example.com"}`)), status: http.StatusConflict},
		{name: "invalid email", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat"}`)), status: http.StatusUnprocessableEntity},
		{name: "over the free limit", server: atContactLimit(fullKey(authServer)), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"over@example.com"}`)), status: http.StatusPaymentRequired},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat@example.com"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn,
			req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat@example.com"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat@example.com"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"pat@example.com"}`)), status: http.StatusServiceUnavailable},
	},
	"getContact": {
		{name: "found", server: fullKey(authServer), before: addedContact, req: bearer(contactPath(http.MethodGet, "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/contacts/pat@example.com")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(contactPath(http.MethodGet, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: contactPath(http.MethodGet, ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(contactPath(http.MethodGet, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(contactPath(http.MethodGet, "")), status: http.StatusServiceUnavailable},
	},
	"updateContact": {
		{name: "changed", server: draftKey(authServer), before: addedContact, req: bearer(contactPath(http.MethodPatch, `{"last_name":"Lee"}`)), status: http.StatusOK},
		{name: "empty", server: fullKey(authServer), before: addedContact, req: bearer(contactPath(http.MethodPatch, `{}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(contactPath(http.MethodPatch, `{"last_name":"Lee"}`)), status: http.StatusNotFound},
		{name: "address taken", server: fullKey(authServer), before: then(addedContact, send(bearer(jsonRequest(http.MethodPost, "/v1/contacts", `{"email":"sam@example.com"}`)))),
			req: bearer(contactPath(http.MethodPatch, `{"email":"sam@example.com"}`)), status: http.StatusConflict},
		{name: "bounced status", server: fullKey(authServer), before: addedContact, req: bearer(contactPath(http.MethodPatch, `{"status":"bounced"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: contactPath(http.MethodPatch, `{"last_name":"Lee"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(contactPath(http.MethodPatch, `{"last_name":"Lee"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(contactPath(http.MethodPatch, `{"last_name":"Lee"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(contactPath(http.MethodPatch, `{"last_name":"Lee"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteContact": {
		{name: "deleted", server: draftKey(authServer), before: addedContact, req: bearer(contactPath(http.MethodDelete, "")), status: http.StatusNoContent},
		{name: "erased", server: fullKey(authServer), before: addedContact, req: bearer(contactPathSuffix(http.MethodDelete, "?erase=true", "")), status: http.StatusNoContent},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/contacts/x")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(contactPath(http.MethodDelete, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: contactPath(http.MethodDelete, ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(contactPath(http.MethodDelete, ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/contacts"))), req: bearer(contactPath(http.MethodDelete, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(contactPath(http.MethodDelete, "")), status: http.StatusServiceUnavailable},
	},
	"createImport": {
		{name: "queued", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports", importBody)), status: http.StatusAccepted},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports", `{"list_source":"form","csv":1}`)), status: http.StatusBadRequest},
		{name: "no email column", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports", `{"list_source":"form","csv":"name\nPat\n"}`)), status: http.StatusUnprocessableEntity},
		{name: "too large", server: fullKey(authServer), req: bearer(tooLargeImport), status: http.StatusRequestEntityTooLarge},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/imports", importBody), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/imports", importBody))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(jsonRequest(http.MethodPost, "/v1/imports", importBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/imports", importBody)), status: http.StatusServiceUnavailable},
	},
	"previewImport": {
		{name: "previewed", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports/preview", previewBody)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports/preview", `{"csv":1}`)), status: http.StatusBadRequest},
		{name: "empty file", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/imports/preview", `{"csv":""}`)), status: http.StatusUnprocessableEntity},
		{name: "too large", server: fullKey(authServer), req: bearer(tooLargePreview), status: http.StatusRequestEntityTooLarge},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/imports/preview", previewBody), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/imports/preview", previewBody))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(jsonRequest(http.MethodPost, "/v1/imports/preview", previewBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/imports/preview", previewBody)), status: http.StatusServiceUnavailable},
	},
	"listCampaigns": {
		{name: "listed", server: draftKey(authServer), before: addedCampaign, req: bearer(request(http.MethodGet, "/v1/campaigns?status=draft")), status: http.StatusOK},
		{name: "bad status", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/campaigns?status=done")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/campaigns"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(request(http.MethodGet, "/v1/campaigns")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/campaigns")), status: http.StatusServiceUnavailable},
	},
	"createCampaign": {
		{name: "created", server: draftKey(authServer), before: addedEmail, req: bearer(newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{"all":true}}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "invalid", server: fullKey(authServer), before: addedEmail, req: bearer(newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{"all":true}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{"all":true}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{"all":true}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(newCampaign(`{"name":"Spring","email_id":"EMAIL","recipients":{"all":true}}`)), status: http.StatusServiceUnavailable},
	},
	"countCampaignRecipients": {
		{name: "counted", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{"all":true}}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":1}`)), status: http.StatusBadRequest},
		{name: "invalid", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{"all":true}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{"all":true}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{"all":true}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/campaigns/recipient-count", `{"recipients":{"all":true}}`)), status: http.StatusServiceUnavailable},
	},
	"getCampaign": {
		{name: "found", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodGet, "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/campaigns/spring")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignPath(http.MethodGet, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: campaignPath(http.MethodGet, ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignPath(http.MethodGet, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignPath(http.MethodGet, "")), status: http.StatusServiceUnavailable},
	},
	"getCampaignReport": {
		{name: "found", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignReportPath()), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/campaigns/spring/report")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignReportPath()), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: campaignReportPath(), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignReportPath()), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignReportPath()), status: http.StatusServiceUnavailable},
	},
	"listCampaignReportRecipients": {
		{name: "listed", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignRecipientsPath(false, "activity=clicked&link=1")), status: http.StatusOK},
		{name: "bad activity", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignRecipientsPath(false, "activity=maybe")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignRecipientsPath(false, "activity=opened")), status: http.StatusNotFound},
		{name: "archived", server: fullKey(authServer), before: archivedCampaign, req: bearer(campaignRecipientsPath(false, "activity=bounced")), status: http.StatusGone},
		{name: "untracked", server: fullKey(authServer), before: untrackedCampaign, req: bearer(campaignRecipientsPath(false, "activity=not_opened")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: campaignRecipientsPath(false, "activity=opened"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignRecipientsPath(false, "activity=opened")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignRecipientsPath(false, "activity=opened")), status: http.StatusServiceUnavailable},
	},
	"exportCampaignReportRecipients": {
		{name: "exported", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignRecipientsPath(true, "activity=clicked&link=1")), status: http.StatusOK},
		{name: "bad activity", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignRecipientsPath(true, "activity=maybe")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignRecipientsPath(true, "activity=opened")), status: http.StatusNotFound},
		{name: "archived", server: fullKey(authServer), before: archivedCampaign, req: bearer(campaignRecipientsPath(true, "activity=bounced")), status: http.StatusGone},
		{name: "untracked", server: fullKey(authServer), before: untrackedCampaign, req: bearer(campaignRecipientsPath(true, "activity=not_opened")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: campaignRecipientsPath(true, "activity=opened"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignRecipientsPath(true, "activity=opened")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignRecipientsPath(true, "activity=opened")), status: http.StatusServiceUnavailable},
	},
	"updateCampaign": {
		{name: "changed", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodPatch, `{"name":"Summer"}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodPatch, `{"name":1}`)), status: http.StatusBadRequest},
		{name: "bad id", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/campaigns/spring", `{"name":"x"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignPath(http.MethodPatch, `{"name":"x"}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodPatch, `{"name":"x","version":7}`)), status: http.StatusConflict},
		{name: "invalid", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodPatch, `{"name":""}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: campaignPath(http.MethodPatch, `{"name":"x"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(campaignPath(http.MethodPatch, `{"name":"x"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignPath(http.MethodPatch, `{"name":"x"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignPath(http.MethodPatch, `{"name":"x"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteCampaign": {
		{name: "deleted", server: draftKey(authServer), before: addedCampaign, req: bearer(campaignPath(http.MethodDelete, "")), status: http.StatusNoContent},
		{name: "past draft", server: fullKey(authServer), before: sendingCampaign, req: bearer(campaignPath(http.MethodDelete, "")), status: http.StatusConflict},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/campaigns/spring")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignPath(http.MethodDelete, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: campaignPath(http.MethodDelete, ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(campaignPath(http.MethodDelete, ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignPath(http.MethodDelete, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignPath(http.MethodDelete, "")), status: http.StatusServiceUnavailable},
	},
	"testCampaign": {
		{name: "sent", server: draftKey(authServer), before: readyCampaign, req: bearer(campaignTest("")), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: readyCampaign, req: bearer(campaignTest(`{"to":"pat@example.com"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignTest("")), status: http.StatusNotFound},
		{name: "tester out of credits", server: fullKey(authServer), before: testerUsedUp, req: bearer(campaignTest("")), status: http.StatusUnprocessableEntity},
		{name: "past scheduled", server: fullKey(authServer), before: sendingCampaign, req: bearer(campaignTest("")), status: http.StatusConflict},
		{name: "not ready", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignTest("")), status: http.StatusUnprocessableEntity},
		{name: "over the day's tests", server: fullKey(authServer), before: testsUsedUp, req: bearer(campaignTest("")), status: http.StatusTooManyRequests},
		{name: "provider down", server: fullKey(authServer), before: failingMail, req: bearer(campaignTest("")), status: http.StatusBadGateway},
		{name: "no credentials", server: authServer, req: campaignTest(""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(campaignTest(""))), status: http.StatusForbidden},
		{name: "no database", server: serverWith(nil), req: bearer(campaignTest("")), status: http.StatusServiceUnavailable},
	},
	"launchCampaign": {
		{name: "launched", server: fullKey(authServer), before: summarized, req: bearer(confirmedLaunch), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: launchable, req: bearer(campaignLaunch(`{"confirm":1}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignLaunch("")), status: http.StatusNotFound},
		{name: "needs confirming", server: fullKey(authServer), before: launchable, req: bearer(campaignLaunch("")), status: http.StatusConflict},
		{name: "not ready", server: fullKey(authServer), before: addedCampaign, req: bearer(campaignLaunch("")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: campaignLaunch(""), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(campaignLaunch("")), status: http.StatusForbidden},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(campaignLaunch(""))), status: http.StatusForbidden},
		{name: "no database", server: serverWith(nil), req: bearer(campaignLaunch("")), status: http.StatusServiceUnavailable},
	},
	"cancelCampaign": {
		{name: "cancelled", server: fullKey(authServer), before: scheduledCampaign, req: bearer(campaignAction("cancel", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodPost, "/v1/campaigns/spring/cancel")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignAction("cancel", "")), status: http.StatusNotFound},
		{name: "already sending", server: fullKey(authServer), before: sendingCampaign, req: bearer(campaignAction("cancel", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: campaignAction("cancel", ""), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(campaignAction("cancel", "")), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignAction("cancel", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignAction("cancel", "")), status: http.StatusServiceUnavailable},
	},
	"rescheduleCampaign": {
		{name: "moved", server: fullKey(authServer), before: scheduledCampaign, req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: scheduledCampaign, req: bearer(campaignAction("reschedule", `{"send_at":"soon"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusNotFound},
		{name: "already sending", server: fullKey(authServer), before: sendingCampaign, req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusConflict},
		{name: "in the past", server: fullKey(authServer), before: scheduledCampaign, req: bearer(campaignAction("reschedule", `{"send_at":"2020-01-01T09:00:00Z"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: campaignAction("reschedule", rescheduleBody), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(campaignAction("reschedule", rescheduleBody)), status: http.StatusServiceUnavailable},
	},
	"listImages": {
		{name: "listed", server: draftKey(authServer), before: send(bearer(jsonRequest(http.MethodPost, "/v1/images", pngUpload))), req: bearer(request(http.MethodGet, "/v1/images")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/images?cursor=nope")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/images"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/images"))), req: bearer(request(http.MethodGet, "/v1/images")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/images")), status: http.StatusServiceUnavailable},
	},
	"uploadImage": {
		{name: "uploaded", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/images", pngUpload)), status: http.StatusCreated},
		{name: "not base64", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/images", `{"data":"%%%"}`)), status: http.StatusBadRequest},
		{name: "too large", server: fullKey(authServer), req: bearer(tooLargeImage), status: http.StatusRequestEntityTooLarge},
		{name: "not an image", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/images", `{"data":"JVBERi0xLjcK"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/images", pngUpload), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/images", pngUpload))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/images"))), req: bearer(jsonRequest(http.MethodPost, "/v1/images", pngUpload)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/images", pngUpload)), status: http.StatusServiceUnavailable},
	},
	"listForms": {
		{name: "listed", server: draftKey(authServer), before: addedForm, req: bearer(request(http.MethodGet, "/v1/forms")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/forms?cursor=nope")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/forms"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(request(http.MethodGet, "/v1/forms")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/forms")), status: http.StatusServiceUnavailable},
	},
	"createForm": {
		{name: "created", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`)), status: http.StatusCreated},
		{name: "with a layout", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", formLayoutBody)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "invalid", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"x","redirect_url":"http://bakery.example"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`)), status: http.StatusServiceUnavailable},
	},
	"getForm": {
		{name: "found", server: draftKey(authServer), before: addedForm, req: bearer(formPath(http.MethodGet, "", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/forms/footer")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(formPath(http.MethodGet, "", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: formPath(http.MethodGet, "", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(formPath(http.MethodGet, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(formPath(http.MethodGet, "", "")), status: http.StatusServiceUnavailable},
	},
	"updateForm": {
		{name: "changed", server: draftKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", `{"button_text":"Join"}`)), status: http.StatusOK},
		{name: "malformed", server: fullKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "bad id", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPatch, "/v1/forms/footer", `{"name":"x"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(formPath(http.MethodPatch, "", `{"name":"x"}`)), status: http.StatusNotFound},
		{name: "invalid", server: fullKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", `{"button_text":""}`)), status: http.StatusUnprocessableEntity},
		{name: "invalid block", server: fullKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", `{"blocks":[{"type":"email"},{"type":"field","key":"company","input":"dropdown"},{"type":"button"}]}`)), status: http.StatusUnprocessableEntity},
		{name: "new layout", server: fullKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", formLayoutBody)), status: http.StatusOK},
		{name: "stale version", server: fullKey(authServer), before: addedForm, req: bearer(formPath(http.MethodPatch, "", `{"name":"x","version":7}`)), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: formPath(http.MethodPatch, "", `{"name":"x"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(formPath(http.MethodPatch, "", `{"name":"x"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(formPath(http.MethodPatch, "", `{"name":"x"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(formPath(http.MethodPatch, "", `{"name":"x"}`)), status: http.StatusServiceUnavailable},
	},
	"deleteForm": {
		{name: "deleted", server: draftKey(authServer), before: addedForm, req: bearer(formPath(http.MethodDelete, "", "")), status: http.StatusNoContent},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/forms/footer")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(formPath(http.MethodDelete, "", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: formPath(http.MethodDelete, "", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(formPath(http.MethodDelete, "", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(formPath(http.MethodDelete, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(formPath(http.MethodDelete, "", "")), status: http.StatusServiceUnavailable},
	},
	"getFormEmbed": {
		{name: "made", server: draftKey(authServer), before: addedForm, req: bearer(formPath(http.MethodGet, "/embed", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/forms/footer/embed")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(formPath(http.MethodGet, "/embed", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: formPath(http.MethodGet, "/embed", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/forms"))), req: bearer(formPath(http.MethodGet, "/embed", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(formPath(http.MethodGet, "/embed", "")), status: http.StatusServiceUnavailable},
	},
	"listEmails": {
		{name: "listed", server: draftKey(authServer), before: addedEmail, req: bearer(request(http.MethodGet, "/v1/emails?limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/emails?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/emails"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(request(http.MethodGet, "/v1/emails")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/emails")), status: http.StatusServiceUnavailable},
	},
	"createEmail": {
		{name: "every block", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", everyBlockEmail)), status: http.StatusCreated},
		{name: "html", server: draftKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"Plain","kind":"html","document":{"html":"<p>Hi</p><a href=\"{{unsubscribe_url}}\">Unsubscribe</a>"}}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x","colour":1}`)), status: http.StatusBadRequest},
		{name: "unknown block", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x","document":{"blocks":[{"type":"video"}]}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/emails", `{"name":"x"}`)), status: http.StatusServiceUnavailable},
	},
	"getEmail": {
		{name: "found", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodGet, "", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/emails/spring")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodGet, "", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodGet, "", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodGet, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodGet, "", "")), status: http.StatusServiceUnavailable},
	},
	"updateEmail": {
		{name: "updated", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPatch, "", `{"version":1,"name":"Spring v2","settings":{"reply_to":null}}`)), status: http.StatusOK},
		{name: "empty", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPatch, "", `{"version":1}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPatch, "", `{"version":1,"name":"x"}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPatch, "", `{"version":7,"name":"x"}`)), status: http.StatusConflict},
		{name: "bad setting", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPatch, "", `{"version":1,"settings":{"content_width":2000}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPatch, "", `{"version":1,"name":"x"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPatch, "", `{"version":1,"name":"x"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPatch, "", `{"version":1,"name":"x"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPatch, "", `{"version":1,"name":"x"}`)), status: http.StatusServiceUnavailable},
	},
	"replaceEmailDocument": {
		{name: "replaced", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`)), status: http.StatusOK},
		{name: "no version", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPut, "/document", `{"document":`+blocksDoc+`}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPut, "/document", `{"version":2,"document":`+blocksDoc+`}`)), status: http.StatusConflict},
		{name: "unknown field", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPut, "/document", `{"version":1,"document":{"blocks":[{"type":"spacer","color":"#000000"}]}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPut, "/document", `{"version":1,"document":`+blocksDoc+`}`)), status: http.StatusServiceUnavailable},
	},
	"importEmailHtml": {
		{name: "imported", server: draftKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`)), status: http.StatusOK},
		{name: "no version", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodPut, "/html", `{"html":`+goodHTML+`}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodPut, "/html", `{"version":3,"html":`+goodHTML+`}`)), status: http.StatusConflict},
		{name: "has a script", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodPut, "/html", `{"version":1,"html":"<script>x()</script>{{unsubscribe_url}}"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPut, "/html", `{"version":1,"html":`+goodHTML+`}`)), status: http.StatusServiceUnavailable},
	},
	"previewEmail": {
		{name: "desktop", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodGet, "/preview", "")), status: http.StatusOK},
		{name: "mobile", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodGet, "/preview?width=mobile", "")), status: http.StatusOK},
		{name: "bad width", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodGet, "/preview?width=tablet", "")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodGet, "/preview", "")), status: http.StatusNotFound},
		{name: "unknown merge tag", server: fullKey(authServer), before: addedEmailFrom(`{"name":"Typo","document":{"blocks":[{"type":"heading","text":"Hi {{name}}"}]}}`), req: bearer(emailPath(http.MethodGet, "/preview", "")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodGet, "/preview", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodGet, "/preview", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodGet, "/preview", "")), status: http.StatusServiceUnavailable},
	},
	"checkEmail": {
		{name: "blocks", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPost, "/check", "")), status: http.StatusOK},
		{name: "html", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodPost, "/check", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodPost, "/v1/emails/spring/check")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPost, "/check", "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPost, "/check", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPost, "/check", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPost, "/check", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPost, "/check", "")), status: http.StatusServiceUnavailable},
	},
	"duplicateEmail": {
		{name: "copied", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPost, "/duplicate", "")), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPost, "/duplicate", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPost, "/duplicate", "")), status: http.StatusNotFound},
		{name: "bad name", server: fullKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodPost, "/duplicate", `{"name":"   "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPost, "/duplicate", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPost, "/duplicate", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPost, "/duplicate", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPost, "/duplicate", "")), status: http.StatusServiceUnavailable},
	},
	"deleteEmail": {
		{name: "deleted", server: draftKey(authServer), before: addedEmail, req: bearer(emailPath(http.MethodDelete, "", "")), status: http.StatusNoContent},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/emails/spring")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodDelete, "", "")), status: http.StatusNotFound},
		{name: "in an automation", server: fullKey(authServer), before: emailInAutomation, req: bearer(emailPath(http.MethodDelete, "", "")), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodDelete, "", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodDelete, "", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodDelete, "", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodDelete, "", "")), status: http.StatusServiceUnavailable},
	},
	"listEmailBlocks": {
		{name: "listed", server: draftKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodGet, "/blocks", "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/emails/spring/blocks")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodGet, "/blocks", "")), status: http.StatusNotFound},
		{name: "html email", server: fullKey(authServer), before: addedHTMLEmail, req: bearer(emailPath(http.MethodGet, "/blocks", "")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodGet, "/blocks", ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodGet, "/blocks", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodGet, "/blocks", "")), status: http.StatusServiceUnavailable},
	},
	"addEmailBlock": {
		{name: "added", server: draftKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"text","text":"Hi"},"after":"h1"}`)), status: http.StatusCreated},
		{name: "no version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks", `{"block":{"type":"spacer"}}`)), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"}}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":2,"block":{"type":"spacer"}}`)), status: http.StatusConflict},
		{name: "after the footer", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"},"after":"foot"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPost, "/blocks", `{"version":1,"block":{"type":"spacer"}}`)), status: http.StatusServiceUnavailable},
	},
	"updateEmailBlock": {
		{name: "updated", server: draftKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPatch, "/blocks/left", `{"version":1,"fields":{"text":"Right"}}`)), status: http.StatusOK},
		{name: "no version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPatch, "/blocks/h1", `{"fields":{"text":"x"}}`)), status: http.StatusBadRequest},
		{name: "unknown block", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPatch, "/blocks/nope", `{"version":1,"fields":{"text":"x"}}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPatch, "/blocks/h1", `{"version":2,"fields":{"text":"x"}}`)), status: http.StatusConflict},
		{name: "bad value", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPatch, "/blocks/h1", `{"version":1,"fields":{"level":9}}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPatch, "/blocks/h1", `{"version":1,"fields":{"text":"x"}}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPatch, "/blocks/h1", `{"version":1,"fields":{"text":"x"}}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPatch, "/blocks/h1", `{"version":1,"fields":{"text":"x"}}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPatch, "/blocks/h1", `{"version":1,"fields":{"text":"x"}}`)), status: http.StatusServiceUnavailable},
	},
	"moveEmailBlock": {
		{name: "moved", server: draftKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks/left/move", `{"version":1,"index":0}`)), status: http.StatusOK},
		{name: "no version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks/h1/move", `{"index":1}`)), status: http.StatusBadRequest},
		{name: "unknown block", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks/nope/move", `{"version":1,"index":0}`)), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks/h1/move", `{"version":2,"index":1}`)), status: http.StatusConflict},
		{name: "the footer", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodPost, "/blocks/foot/move", `{"version":1,"index":0}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodPost, "/blocks/h1/move", `{"version":1,"index":1}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodPost, "/blocks/h1/move", `{"version":1,"index":1}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodPost, "/blocks/h1/move", `{"version":1,"index":1}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodPost, "/blocks/h1/move", `{"version":1,"index":1}`)), status: http.StatusServiceUnavailable},
	},
	"removeEmailBlock": {
		{name: "removed", server: draftKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodDelete, "/blocks/cols?version=1", "")), status: http.StatusOK},
		{name: "no version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodDelete, "/blocks/h1", "")), status: http.StatusBadRequest},
		{name: "unknown block", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodDelete, "/blocks/nope?version=1", "")), status: http.StatusNotFound},
		{name: "stale version", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodDelete, "/blocks/h1?version=2", "")), status: http.StatusConflict},
		{name: "the footer", server: fullKey(authServer), before: addedBlockEmail, req: bearer(emailPath(http.MethodDelete, "/blocks/foot?version=1", "")), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: emailPath(http.MethodDelete, "/blocks/h1?version=1", ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(emailPath(http.MethodDelete, "/blocks/h1?version=1", ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/emails"))), req: bearer(emailPath(http.MethodDelete, "/blocks/h1?version=1", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(emailPath(http.MethodDelete, "/blocks/h1?version=1", "")), status: http.StatusServiceUnavailable},
	},
	"listImports": {
		{name: "listed", server: draftKey(authServer), before: addedImport, req: bearer(request(http.MethodGet, "/v1/imports?limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/imports?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/imports"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(request(http.MethodGet, "/v1/imports")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/imports")), status: http.StatusServiceUnavailable},
	},
	"getImport": {
		{name: "found", server: draftKey(authServer), before: addedImport, req: bearer(importPath("")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/imports/x")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(importPath("")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: importPath(""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(importPath("")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(importPath("")), status: http.StatusServiceUnavailable},
	},
	"listImportSkippedRows": {
		{name: "listed", server: draftKey(authServer), before: addedImport, req: bearer(importPath("/skipped-rows?limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), before: addedImport, req: bearer(importPath("/skipped-rows?cursor=" + EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(importPath("/skipped-rows")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: importPath("/skipped-rows"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(importPath("/skipped-rows")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(importPath("/skipped-rows")), status: http.StatusServiceUnavailable},
	},
	"exportImportSkippedRows": {
		{name: "exported", server: draftKey(authServer), before: addedImport, req: bearer(importPath("/skipped-rows/export")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/imports/nope/skipped-rows/export")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(importPath("/skipped-rows/export")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: importPath("/skipped-rows/export"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/imports"))), req: bearer(importPath("/skipped-rows/export")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(importPath("/skipped-rows/export")), status: http.StatusServiceUnavailable},
	},
	"listDomains": {
		{name: "draft key", server: draftKey(authServer), before: addedDomain, req: bearer(request(http.MethodGet, "/v1/domains")), status: http.StatusOK},
		{name: "by name", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/domains?name=example.com&limit=5")), status: http.StatusOK},
		{name: "bad cursor", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/domains?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/domains"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/domains"))),
			req: bearer(request(http.MethodGet, "/v1/domains")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/domains")), status: http.StatusServiceUnavailable},
	},
	"createDomain": {
		{name: "created", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":1}`)), status: http.StatusBadRequest},
		{name: "invalid name", server: fullKey(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"com"}`)), status: http.StatusUnprocessableEntity},
		{name: "already added", server: fullKey(authServer), before: addedDomain,
			req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`)), status: http.StatusConflict},
		{name: "no credentials", server: authServer, req: jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn,
			req: fromAnotherSite(withSession(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/domains"))),
			req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(jsonRequest(http.MethodPost, "/v1/domains", `{"name":"example.com"}`)), status: http.StatusServiceUnavailable},
	},
	"getDomain": {
		{name: "found", server: fullKey(authServer), before: addedDomain, req: bearer(domainPath(http.MethodGet, "")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/domains/example.com")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(domainPath(http.MethodGet, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: domainPath(http.MethodGet, ""), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/domains"))),
			req: bearer(domainPath(http.MethodGet, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(domainPath(http.MethodGet, "")), status: http.StatusServiceUnavailable},
	},
	"deleteDomain": {
		{name: "deleted", server: fullKey(authServer), before: addedDomain, req: bearer(domainPath(http.MethodDelete, "")), status: http.StatusNoContent},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/domains/x")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(domainPath(http.MethodDelete, "")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: domainPath(http.MethodDelete, ""), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(domainPath(http.MethodDelete, ""))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/domains"))),
			req: bearer(domainPath(http.MethodDelete, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(domainPath(http.MethodDelete, "")), status: http.StatusServiceUnavailable},
	},
	"verifyDomain": {
		{name: "checked", server: draftKey(authServer), before: addedDomain, req: bearer(domainPath(http.MethodPost, "/verify")), status: http.StatusOK},
		{name: "bad id", server: fullKey(authServer), req: bearer(request(http.MethodPost, "/v1/domains/x/verify")), status: http.StatusBadRequest},
		{name: "unknown", server: fullKey(authServer), req: bearer(domainPath(http.MethodPost, "/verify")), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: domainPath(http.MethodPost, "/verify"), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(domainPath(http.MethodPost, "/verify"))), status: http.StatusForbidden},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/domains"))),
			req: bearer(domainPath(http.MethodPost, "/verify")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(domainPath(http.MethodPost, "/verify")), status: http.StatusServiceUnavailable},
	},
	"getCredits": {
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/credits")), status: http.StatusOK},
		{name: "web session", server: authServer, before: signedIn, req: withSession(request(http.MethodGet, "/v1/credits")), status: http.StatusOK},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/credits"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/credits"))),
			req: bearer(request(http.MethodGet, "/v1/credits")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/credits")), status: http.StatusServiceUnavailable},
	},
	"createCreditCheckout": {
		{name: "full key", server: paidAccount(fullKey(authServer)), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(checkoutRequest(`{"pack":10}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: checkoutRequest(`{"pack":"10k"}`), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusForbidden},
		{name: "free plan", server: fullKey(authServer), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusConflict},
		{name: "unknown pack", server: fullKey(authServer), req: bearer(checkoutRequest(`{"pack":"5k"}`)), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(checkoutRequest(`{"pack":"10k"}`))),
			req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusTooManyRequests},
		{name: "stripe refuses", server: paidAccount(fullKey(stripeRefuses(authServer))), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusBadGateway},
		{name: "not set up", server: fullKey(noStripe(authServer)), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusServiceUnavailable},
		{name: "no database", server: serverWith(nil), req: bearer(checkoutRequest(`{"pack":"10k"}`)), status: http.StatusServiceUnavailable},
	},
	"getPlan": {
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/plan")), status: http.StatusOK},
		{name: "web session", server: authServer, before: signedIn, req: withSession(request(http.MethodGet, "/v1/plan")), status: http.StatusOK},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/plan"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/plan"))),
			req: bearer(request(http.MethodGet, "/v1/plan")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/plan")), status: http.StatusServiceUnavailable},
	},
	"createPlanCheckout": {
		{name: "monthly", server: fullKey(authServer), req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusCreated},
		{name: "malformed", server: fullKey(authServer), req: bearer(planRequest(`{"interval":1}`)), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: planRequest(`{"interval":"month"}`), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusForbidden},
		{name: "already subscribed", server: paidAccount(fullKey(authServer)), req: bearer(planRequest(`{"interval":"year"}`)), status: http.StatusConflict},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/plan"))),
			req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusTooManyRequests},
		{name: "stripe refuses", server: fullKey(stripeRefuses(authServer)), req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusBadGateway},
		{name: "not set up", server: fullKey(noStripe(authServer)), req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusServiceUnavailable},
		{name: "no database", server: serverWith(nil), req: bearer(planRequest(`{"interval":"month"}`)), status: http.StatusServiceUnavailable},
	},
	"createPlanPortal": {
		{name: "subscribed", server: paidAccount(fullKey(authServer)), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusCreated},
		{name: "no credentials", server: authServer, req: request(http.MethodPost, "/v1/plan/portal"), status: http.StatusUnauthorized},
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusForbidden},
		{name: "not subscribed", server: fullKey(authServer), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusConflict},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/plan"))),
			req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusTooManyRequests},
		{name: "stripe refuses", server: paidAccount(fullKey(stripeRefuses(authServer))), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusBadGateway},
		{name: "not set up", server: paidAccount(fullKey(noStripe(authServer))), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusServiceUnavailable},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodPost, "/v1/plan/portal")), status: http.StatusServiceUnavailable},
	},
	"listCreditTransactions": {
		{name: "web session", server: authServer, before: signedIn, req: withSession(request(http.MethodGet, "/v1/credits/transactions?limit=10")), status: http.StatusOK},
		{name: "bad cursor", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/credits/transactions?cursor="+EncodeCursor("x"))), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/credits/transactions"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/credits/transactions"))),
			req: bearer(request(http.MethodGet, "/v1/credits/transactions")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/credits/transactions")), status: http.StatusServiceUnavailable},
	},
	"createDeviceLogin": {
		{name: "no body", server: authServer, req: request(http.MethodPost, "/v1/device-logins"), status: http.StatusCreated},
		{name: "client name", server: authServer, req: jsonRequest(http.MethodPost, "/v1/device-logins", `{"client_name":"pat-laptop"}`), status: http.StatusCreated},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/device-logins", `{"client_name":1}`), status: http.StatusBadRequest},
		{name: "rate limited", server: rateLimitedAuthServer, before: send(request(http.MethodPost, "/v1/device-logins")),
			req: request(http.MethodPost, "/v1/device-logins"), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: request(http.MethodPost, "/v1/device-logins"), status: http.StatusServiceUnavailable},
	},
	"pollDeviceLogin": {
		{name: "approved", server: authServer, before: then(startedForSignedIn, send(withSession(userCodePath(http.MethodPost, "/approve")))), req: pollRequest, status: http.StatusOK},
		{name: "pending", server: authServer, before: startedDeviceLogin, req: pollRequest, status: http.StatusAccepted},
		{name: "denied", server: authServer, before: then(startedForSignedIn, send(withSession(userCodePath(http.MethodPost, "/deny")))), req: pollRequest, status: http.StatusForbidden},
		{name: "unknown", server: authServer, req: pollRequest, status: http.StatusGone},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/device-logins/token", `{}{}`), status: http.StatusBadRequest},
		{name: "too fast", server: authServer, before: then(startedDeviceLogin, send(pollRequest)), req: pollRequest, status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: pollRequest, status: http.StatusServiceUnavailable},
	},
	"getDeviceLogin": {
		{name: "pending", server: authServer, before: startedForSignedIn, req: withSession(userCodePath(http.MethodGet, "")), status: http.StatusOK},
		{name: "no session", server: authServer, before: startedDeviceLogin, req: userCodePath(http.MethodGet, ""), status: http.StatusUnauthorized},
		{name: "unknown code", server: authServer, before: signedIn, req: withSession(userCodePath(http.MethodGet, "")), status: http.StatusNotFound},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/whoami"))),
			req: bearer(userCodePath(http.MethodGet, "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: withSession(userCodePath(http.MethodGet, "")), status: http.StatusServiceUnavailable},
	},
	"approveDeviceLogin": {
		{name: "pending", server: authServer, before: startedForSignedIn, req: withSession(userCodePath(http.MethodPost, "/approve")), status: http.StatusNoContent},
		{name: "no session", server: authServer, before: startedDeviceLogin, req: userCodePath(http.MethodPost, "/approve"), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: startedForSignedIn, req: fromAnotherSite(withSession(userCodePath(http.MethodPost, "/approve"))), status: http.StatusForbidden},
		{name: "unknown code", server: authServer, before: signedIn, req: withSession(userCodePath(http.MethodPost, "/approve")), status: http.StatusNotFound},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/whoami"))),
			req: bearer(userCodePath(http.MethodPost, "/approve")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: withSession(userCodePath(http.MethodPost, "/approve")), status: http.StatusServiceUnavailable},
	},
	"denyDeviceLogin": {
		{name: "pending", server: authServer, before: startedForSignedIn, req: withSession(userCodePath(http.MethodPost, "/deny")), status: http.StatusNoContent},
		{name: "no session", server: authServer, before: startedDeviceLogin, req: userCodePath(http.MethodPost, "/deny"), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: startedForSignedIn, req: fromAnotherSite(withSession(userCodePath(http.MethodPost, "/deny"))), status: http.StatusForbidden},
		{name: "unknown code", server: authServer, before: signedIn, req: withSession(userCodePath(http.MethodPost, "/deny")), status: http.StatusNotFound},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/whoami"))),
			req: bearer(userCodePath(http.MethodPost, "/deny")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: withSession(userCodePath(http.MethodPost, "/deny")), status: http.StatusServiceUnavailable},
	},
	"revokeCurrentCliToken": {
		{name: "CLI token", server: withCLIToken(authServer), req: bearer(request(http.MethodDelete, "/v1/cli-tokens/current")), status: http.StatusNoContent},
		{name: "API key", server: fullKey(authServer), req: bearer(request(http.MethodDelete, "/v1/cli-tokens/current")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodDelete, "/v1/cli-tokens/current"), status: http.StatusUnauthorized},
		{name: "rate limited", server: withCLIToken(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/whoami"))),
			req: bearer(request(http.MethodDelete, "/v1/cli-tokens/current")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodDelete, "/v1/cli-tokens/current")), status: http.StatusServiceUnavailable},
	},
	"getWhoami": {
		{name: "draft key", server: draftKey(authServer), req: bearer(request(http.MethodGet, "/v1/whoami")), status: http.StatusOK},
		{name: "CLI token", server: withCLIToken(authServer), req: bearer(request(http.MethodGet, "/v1/whoami")), status: http.StatusOK},
		{name: "web session", server: authServer, before: signedIn, req: withSession(request(http.MethodGet, "/v1/whoami")), status: http.StatusOK},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/whoami"), status: http.StatusUnauthorized},
		{name: "rate limited", server: fullKey(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/whoami"))),
			req: bearer(request(http.MethodGet, "/v1/whoami")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/whoami")), status: http.StatusServiceUnavailable},
	},
	"createSignIn": {
		{name: "known address", server: authServer, before: signedIn, req: jsonRequest(http.MethodPost, "/v1/sign-in", signInBody), status: http.StatusAccepted},
		{name: "unknown address", server: authServer, req: jsonRequest(http.MethodPost, "/v1/sign-in", signInBody), status: http.StatusAccepted},
		{name: "malformed", server: authServer, req: jsonRequest(http.MethodPost, "/v1/sign-in", `{"email":1}`), status: http.StatusBadRequest},
		{name: "bad address", server: authServer, req: jsonRequest(http.MethodPost, "/v1/sign-in", `{"email":"not an address"}`), status: http.StatusUnprocessableEntity},
		{name: "rate limited", server: rateLimitedAuthServer, before: send(jsonRequest(http.MethodPost, "/v1/sign-in", signInBody)),
			req: jsonRequest(http.MethodPost, "/v1/sign-in", signInBody), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: jsonRequest(http.MethodPost, "/v1/sign-in", signInBody), status: http.StatusServiceUnavailable},
	},
	"getCurrentSession": {
		{name: "signed in", server: authServer, before: signedIn, req: withSession(request(http.MethodGet, "/v1/sessions/current")), status: http.StatusOK},
		{name: "no cookie", server: authServer, req: request(http.MethodGet, "/v1/sessions/current"), status: http.StatusUnauthorized},
		{name: "unknown session", server: authServer, req: withSession(request(http.MethodGet, "/v1/sessions/current")), status: http.StatusUnauthorized},
		{name: "no database", server: serverWith(nil), req: withSession(request(http.MethodGet, "/v1/sessions/current")), status: http.StatusServiceUnavailable},
	},
	"deleteCurrentSession": {
		{name: "signed in", server: authServer, before: signedIn, req: withSession(request(http.MethodDelete, "/v1/sessions/current")), status: http.StatusNoContent},
		{name: "no cookie", server: authServer, req: request(http.MethodDelete, "/v1/sessions/current"), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(request(http.MethodDelete, "/v1/sessions/current"))), status: http.StatusForbidden},
		{name: "no database", server: serverWith(nil), req: withSession(request(http.MethodDelete, "/v1/sessions/current")), status: http.StatusServiceUnavailable},
	},
	"deleteAllSessions": {
		{name: "signed in", server: authServer, before: signedIn, req: withSession(request(http.MethodDelete, "/v1/sessions")), status: http.StatusNoContent},
		{name: "no cookie", server: authServer, req: request(http.MethodDelete, "/v1/sessions"), status: http.StatusUnauthorized},
		{name: "from another site", server: authServer, before: signedIn, req: fromAnotherSite(withSession(request(http.MethodDelete, "/v1/sessions"))), status: http.StatusForbidden},
		{name: "no database", server: serverWith(nil), req: withSession(request(http.MethodDelete, "/v1/sessions")), status: http.StatusServiceUnavailable},
	},
	"findAdminAccounts": {
		{name: "found", server: asAdmin(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts?q=staff", "")), status: http.StatusOK},
		{name: "no q", server: asAdmin(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts", "")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodGet, "/v1/admin/accounts?q=staff", ""), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts?q=staff", "")), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts?q=staff", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts?q=staff", "")), status: http.StatusServiceUnavailable},
	},
	"getAdminAccount": {
		{name: "found", server: asAdmin(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts/ACCOUNT", "")), status: http.StatusOK},
		{name: "bad id", server: asAdmin(authServer), req: bearer(request(http.MethodGet, "/v1/admin/accounts/pat")), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(request(http.MethodGet, "/v1/admin/accounts/"+noSuchID)), status: http.StatusNotFound},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodGet, "/v1/admin/accounts/ACCOUNT", ""), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts/ACCOUNT", "")), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts/ACCOUNT", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodGet, "/v1/admin/accounts/ACCOUNT", "")), status: http.StatusServiceUnavailable},
	},
	"pauseAccount": {
		{name: "done", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/pause", adminReasonBody)), status: http.StatusNotFound},
		{name: "no reason", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/pause", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"unpauseAccount": {
		{name: "done", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/unpause", adminReasonBody)), status: http.StatusNotFound},
		{name: "no reason", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/unpause", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"grantTester": {
		{name: "done", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/grant-tester", `{"credits":200,"reason":"Invited to test"}`)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/grant-tester", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/grant-tester", adminReasonBody)), status: http.StatusNotFound},
		{name: "waiting for review", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/grant-tester", adminReasonBody)), status: http.StatusConflict},
		{name: "too many credits", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/grant-tester", `{"credits":10001,"reason":"x"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/grant-tester", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/grant-tester", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/grant-tester", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/grant-tester", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"revokeTester": {
		{name: "done", server: asAdmin(authServer), before: testerTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/revoke-tester", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: testerTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/revoke-tester", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/revoke-tester", adminReasonBody)), status: http.StatusNotFound},
		{name: "not a tester", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/revoke-tester", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: testerTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/revoke-tester", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/revoke-tester", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/revoke-tester", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/revoke-tester", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/revoke-tester", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"suspendAccount": {
		{name: "done", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/suspend", adminReasonBody)), status: http.StatusNotFound},
		{name: "suspended already", server: asAdmin(authServer), before: suspendedTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/suspend", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"unsuspendAccount": {
		{name: "done", server: asAdmin(authServer), before: suspendedTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: suspendedTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/unsuspend", adminReasonBody)), status: http.StatusNotFound},
		{name: "not suspended", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: suspendedTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/unsuspend", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"listSignupReviews": {
		{name: "found", server: asAdmin(authServer), before: waitingTarget, req: bearer(request(http.MethodGet, "/v1/admin/signups")), status: http.StatusOK},
		{name: "bad limit", server: asAdmin(authServer), req: bearer(request(http.MethodGet, "/v1/admin/signups?limit=many")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: request(http.MethodGet, "/v1/admin/signups"), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(request(http.MethodGet, "/v1/admin/signups")), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(request(http.MethodGet, "/v1/admin/signups")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(request(http.MethodGet, "/v1/admin/signups")), status: http.StatusServiceUnavailable},
	},
	"approveSignup": {
		{name: "done", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/approve-signup", adminReasonBody)), status: http.StatusNotFound},
		{name: "not waiting", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/approve-signup", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"rejectSignup": {
		{name: "done", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", `{"reason":`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/reject-signup", adminReasonBody)), status: http.StatusNotFound},
		{name: "not waiting", server: asAdmin(authServer), before: targetAccount, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: waitingTarget, req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/TARGET/reject-signup", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"grantCredits": {
		{name: "granted", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":500,"reason":"Goodwill for the outage"}`)), status: http.StatusOK},
		{name: "malformed", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":"lots"}`)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/accounts/"+noSuchID+"/credits", `{"amount":500,"reason":"Goodwill for the outage"}`)), status: http.StatusNotFound},
		{name: "no amount", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":0,"reason":"Goodwill"}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":500,"reason":"Goodwill for the outage"}`), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":500,"reason":"Goodwill for the outage"}`)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":500,"reason":"Goodwill for the outage"}`)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/accounts/ACCOUNT/credits", `{"amount":500,"reason":"Goodwill for the outage"}`)), status: http.StatusServiceUnavailable},
	},
	"stopCampaign": {
		{name: "stopped", server: asAdmin(authServer), before: sendingCampaign, req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusOK},
		{name: "bad id", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/campaigns/spring/stop", adminReasonBody)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusNotFound},
		{name: "a draft", server: asAdmin(authServer), before: addedCampaign, req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: sendingCampaign, req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/campaigns/CAMPAIGN/stop", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"approveImport": {
		{name: "approved", server: asAdmin(authServer), before: heldImport, req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusOK},
		{name: "bad id", server: asAdmin(authServer), req: bearer(jsonRequest(http.MethodPost, "/v1/admin/imports/big/approve", adminReasonBody)), status: http.StatusBadRequest},
		{name: "unknown", server: asAdmin(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusNotFound},
		{name: "not held", server: asAdmin(authServer), before: approvedImport, req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusConflict},
		{name: "no reason", server: asAdmin(authServer), before: heldImport, req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", `{"reason":" "}`)), status: http.StatusUnprocessableEntity},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodPost, "/v1/admin/imports/IMPORT/approve", adminReasonBody)), status: http.StatusServiceUnavailable},
	},
	"listAdminActions": {
		{name: "listed", server: asAdmin(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/actions?account_id=ACCOUNT", "")), status: http.StatusOK},
		{name: "bad account", server: asAdmin(authServer), req: bearer(request(http.MethodGet, "/v1/admin/actions?account_id=pat")), status: http.StatusBadRequest},
		{name: "no credentials", server: authServer, req: adminPath(http.MethodGet, "/v1/admin/actions?account_id=ACCOUNT", ""), status: http.StatusUnauthorized},
		{name: "not an admin", server: fullKey(authServer), req: bearer(adminPath(http.MethodGet, "/v1/admin/actions?account_id=ACCOUNT", "")), status: http.StatusForbidden},
		{name: "rate limited", server: asAdmin(rateLimitedAuthServer), before: send(bearer(request(http.MethodGet, "/v1/campaigns"))), req: bearer(adminPath(http.MethodGet, "/v1/admin/actions?account_id=ACCOUNT", "")), status: http.StatusTooManyRequests},
		{name: "no database", server: serverWith(nil), req: bearer(adminPath(http.MethodGet, "/v1/admin/actions?account_id=ACCOUNT", "")), status: http.StatusServiceUnavailable},
	},
}

// accountUpdate sets every account setting.
const accountUpdate = `{"name":"Pat's Bakery","from_name":"Pat","from_email":"news@patsbakery.example",` +
	`"postal_address":"Pat's Bakery\n12 Main St\nSpringfield, IL 62701","time_zone":"America/Chicago"}`

// acceptTermsBody accepts the current version of the terms.
var acceptTermsBody = `{"version":"` + policy.Current().ID + `"}`

const noSuchID = "00000000-0000-4000-8000-000000000000"

func serverWith(db Pinger) func(*testing.T) *Server {
	return func(*testing.T) *Server { return newServer(db) }
}

func request(method, path string) func(*testing.T) *http.Request {
	return func(*testing.T) *http.Request { return httptest.NewRequest(method, path, nil) }
}

func jsonRequest(method, path, body string) func(*testing.T) *http.Request {
	return func(*testing.T) *http.Request {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
}

// send runs req through the handler and ignores the answer.
func send(req func(*testing.T) *http.Request) func(*testing.T, http.Handler) {
	return func(t *testing.T, h http.Handler) { h.ServeHTTP(httptest.NewRecorder(), req(t)) }
}

type specOperation struct {
	id, method, path string
	statuses         []int
}

// loadContract parses the spec and builds its validator. Both take seconds
// under -race, so they're done once and shared by the tests that read them
// (MG-156); the validator is safe for concurrent use. Problems with the
// spec are reported to every caller.
func loadContract(t *testing.T) (validator.Validator, []specOperation) {
	t.Helper()
	c := loadedContract()
	for _, p := range c.problems {
		t.Error(p)
	}
	if c.fatal != "" {
		t.Fatal(c.fatal)
	}
	return c.v, c.ops
}

type contract struct {
	v        validator.Validator
	ops      []specOperation
	problems []string // each fails the test that loads the spec
	fatal    string   // stops it
}

var loadedContract = sync.OnceValue(func() contract {
	var c contract
	spec, err := os.ReadFile(specPath)
	if err != nil {
		c.fatal = err.Error()
		return c
	}
	doc, err := libopenapi.NewDocument(spec)
	if err != nil {
		c.fatal = fmt.Sprintf("parse spec: %v", err)
		return c
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		c.fatal = fmt.Sprintf("build spec model: %v", err)
		return c
	}
	for path, item := range model.Model.Paths.PathItems.FromOldest() {
		for method, op := range item.GetOperations().FromOldest() {
			o := specOperation{id: op.OperationId, method: strings.ToUpper(method), path: path}
			if op.OperationId == "" {
				c.problems = append(c.problems, fmt.Sprintf("%s %s has no operationId", o.method, path))
			}
			for code := range op.Responses.Codes.KeysFromOldest() {
				n, err := strconv.Atoi(code)
				if err != nil {
					c.problems = append(c.problems, fmt.Sprintf("%s: response %q: use explicit status codes", op.OperationId, code))
					continue
				}
				o.statuses = append(o.statuses, n)
			}
			c.ops = append(c.ops, o)
		}
	}
	v, errs := validator.NewValidator(doc)
	if len(errs) > 0 {
		c.fatal = fmt.Sprintf("build validator: %v", errs)
		return c
	}
	c.v = v
	return c
})

// TestContract runs every operation in api/openapi.yaml against a test server.
func TestContract(t *testing.T) {
	v, ops := loadContract(t)
	if len(ops) == 0 {
		t.Fatal("the spec has no operations")
	}
	known := map[string]bool{}
	for _, op := range ops {
		known[op.id] = true
		// Operations and their cases run in parallel (MG-156): each case
		// makes its own server, database and account, so none sees another's
		// rows. A case must not change package state that another could read.
		t.Run(op.id, func(t *testing.T) {
			t.Parallel()
			cases, ok := contractCases[op.id]
			if !ok {
				t.Fatalf("%s %s has no entry in contractCases", op.method, op.path)
			}
			var mu sync.Mutex // guards tested and skipped
			tested := map[int]bool{}
			skipped := false
			// Cleanup runs once every case, parallel ones included, has
			// finished.
			t.Cleanup(func() {
				mu.Lock()
				defer mu.Unlock()
				if skipped {
					t.Log("some cases were skipped (no test database), so response coverage isn't checked")
					return
				}
				for _, code := range op.statuses {
					if !tested[code] {
						t.Errorf("documented response %d has no passing contract case", code)
					}
				}
			})
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					t.Parallel()
					defer func() {
						if t.Skipped() {
							mu.Lock()
							skipped = true
							mu.Unlock()
						}
					}()
					s := c.server(t)
					h := s.Handler()
					if c.before != nil {
						c.before(t, h)
					}
					req := c.req(t)
					if req.Method != op.method {
						t.Fatalf("case sends %s, operation is %s", req.Method, op.method)
					}
					if _, pattern := s.routes().Handler(req); pattern == "/" || pattern == "" {
						t.Fatalf("%s %s reaches no handler", req.Method, req.URL.Path)
					}

					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, req)
					resp := rec.Result()
					defer func() { _ = resp.Body.Close() }()
					if resp.StatusCode != c.status {
						t.Fatalf("status = %d, want %d; body %s", resp.StatusCode, c.status, rec.Body.String())
					}
					if !slices.Contains(op.statuses, resp.StatusCode) {
						t.Fatalf("status %d isn't documented for %s", resp.StatusCode, op.id)
					}
					if ok, verrs := v.ValidateHttpResponse(req, resp); !ok {
						for _, e := range verrs {
							t.Errorf("response doesn't match the spec: %s (%s)", e.Message, e.Reason)
							for _, se := range e.SchemaValidationErrors {
								t.Errorf("  %s: %s", se.FieldPath, se.Reason)
							}
						}
					}
					mu.Lock()
					tested[resp.StatusCode] = true
					mu.Unlock()
				})
			}
		})
	}
	for id := range contractCases {
		if !known[id] {
			t.Errorf("contractCases has %q, which isn't in the spec", id)
		}
	}
}

// TestContractValidatorCatchesMismatch guards TestContract itself: a response
// that breaks the spec must fail validation.
func TestContractValidatorCatchesMismatch(t *testing.T) {
	v, _ := loadContract(t)
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"wrong enum":          {http.StatusOK, `{"status":"maybe","version":"v1"}`},
		"missing field":       {http.StatusOK, `{"status":"ok"}`},
		"undocumented status": {http.StatusTeapot, `{"status":"ok","version":"v1"}`},
		"error without hint":  {http.StatusServiceUnavailable, `{"error":{"code":"x","message":"y"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			rec.WriteHeader(tc.status)
			_, _ = rec.WriteString(tc.body)
			if ok, _ := v.ValidateHttpResponse(req, rec.Result()); ok {
				t.Error("validator accepted a response that breaks the spec")
			}
		})
	}
}
