package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/auth"
	"github.com/gremlin-technologies/mailgoose/internal/dbtest"
)

type harness struct {
	svc       *Service
	acc, acc2 string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := dbtest.New(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	h := &harness{svc: &Service{DB: db, Now: func() time.Time { now = now.Add(time.Second); return now }}}
	for _, p := range []*string{&h.acc, &h.acc2} {
		if err := db.QueryRow(context.Background(), `INSERT INTO accounts (name) VALUES ('A') RETURNING id`).Scan(p); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *harness) tag(t *testing.T, account, name string) string {
	t.Helper()
	var id string
	if err := h.svc.DB.QueryRow(context.Background(), `INSERT INTO tags (account_id, name) VALUES ($1, $2) RETURNING id`, account, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *harness) form(t *testing.T, account string) string {
	t.Helper()
	var id string
	if err := h.svc.DB.QueryRow(context.Background(), `INSERT INTO forms (account_id, name, blocks, success_message, confirm_subject, confirm_text, signing_key)
		VALUES ($1, 'Footer', '[{"type":"email"},{"type":"button","text":"Go"}]', 'Thanks', 'Confirm', 'Please', '\x00') RETURNING id`, account).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateGetListRenameDelete(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, h.acc, "vip")
	a, err := h.svc.Create(ctx, h.acc, "  Welcome  ", &Trigger{Type: TriggerTagAdded, TagID: &vip}, false)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Welcome" || a.Status != StatusDraft || a.DraftVersion != 1 || a.Live != nil || a.LiveVersion != nil ||
		a.Draft.Trigger.Type != TriggerTagAdded || len(a.Draft.Steps) != 0 || len(a.Problems()) != 0 {
		t.Errorf("created %+v", a)
	}
	if _, err := h.svc.Create(ctx, h.acc, "welcome", nil, false); !errors.Is(err, ErrExists) {
		t.Errorf("same name: %v", err)
	}
	// Another account may use the name, and can't see this one.
	if _, err := h.svc.Create(ctx, h.acc2, "Welcome", nil, false); err != nil {
		t.Errorf("other account: %v", err)
	}
	if _, err := h.svc.Get(ctx, h.acc2, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other account's get: %v", err)
	}
	var ve *auth.ValidationError
	if _, err := h.svc.Create(ctx, h.acc, " ", nil, false); !errors.As(err, &ve) || ve.Code != "invalid_automation_name" {
		t.Errorf("blank name: %v", err)
	}

	// Without a trigger, the draft says so.
	b, err := h.svc.Create(ctx, h.acc, "Another", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Draft.Reentry || problemCodes(b.Problems()) != "trigger:no_trigger" {
		t.Errorf("no trigger: %+v %v", b.Draft, b.Problems())
	}

	list, err := h.svc.List(ctx, h.acc, "", nil, 10)
	if err != nil || len(list) != 2 || list[0].Name != "Another" || list[1].Name != "Welcome" {
		t.Fatalf("list: %v %v", list, err)
	}
	page, err := h.svc.List(ctx, h.acc, "", &Cursor{Name: list[0].Name, ID: list[0].ID}, 10)
	if err != nil || len(page) != 1 || page[0].ID != a.ID {
		t.Errorf("after cursor: %v %v", page, err)
	}
	byName, err := h.svc.List(ctx, h.acc, "WELCOME", nil, 10)
	if err != nil || len(byName) != 1 || byName[0].ID != a.ID {
		t.Errorf("by name: %v %v", byName, err)
	}

	// A rename keeps the draft version; a trigger or reentry change counts
	// one.
	name := "Welcome series"
	a, err = h.svc.Update(ctx, h.acc, a.ID, Update{Name: &name})
	if err != nil || a.Name != name || a.DraftVersion != 1 {
		t.Fatalf("rename: %+v %v", a, err)
	}
	if _, err := h.svc.Update(ctx, h.acc, b.ID, Update{Name: &name}); !errors.Is(err, ErrExists) {
		t.Errorf("rename to a taken name: %v", err)
	}
	yes := true
	a, err = h.svc.Update(ctx, h.acc, a.ID, Update{SetTrigger: true, Trigger: &Trigger{Type: TriggerSignedUp}, Reentry: &yes})
	if err != nil || a.DraftVersion != 2 || a.Draft.Trigger.Type != TriggerSignedUp || a.Draft.Trigger.FormID != nil || !a.Draft.Reentry {
		t.Fatalf("trigger: %+v %v", a, err)
	}
	a, err = h.svc.Update(ctx, h.acc, a.ID, Update{SetTrigger: true})
	if err != nil || a.DraftVersion != 3 || a.Draft.Trigger != nil || problemCodes(a.Problems()) != "trigger:no_trigger" {
		t.Fatalf("clear trigger: %+v %v", a, err)
	}
	if _, err := h.svc.Update(ctx, h.acc, "nope", Update{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}

	if err := h.svc.Delete(ctx, h.acc2, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other account's delete: %v", err)
	}
	if err := h.svc.Delete(ctx, h.acc, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Get(ctx, h.acc, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}

// A trigger names one of the account's own tags and forms.
func TestTriggerRefs(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	other := h.tag(t, h.acc2, "vip")
	otherForm := h.form(t, h.acc2)
	var re *RefError
	if _, err := h.svc.Create(ctx, h.acc, "A", &Trigger{Type: TriggerTagRemoved, TagID: &other}, false); !errors.As(err, &re) ||
		re.Code != "unknown_tag" || re.Field != "trigger.tag_id" {
		t.Errorf("another account's tag: %v", err)
	}
	if _, err := h.svc.Create(ctx, h.acc, "A", &Trigger{Type: TriggerSignedUp, FormID: &otherForm}, false); !errors.As(err, &re) || re.Code != "unknown_form" {
		t.Errorf("another account's form: %v", err)
	}
	form := h.form(t, h.acc)
	a, err := h.svc.Create(ctx, h.acc, "A", &Trigger{Type: TriggerSignedUp, FormID: &form}, false)
	if err != nil || *a.Draft.Trigger.FormID != form {
		t.Fatalf("own form: %v %v", a, err)
	}
	if _, err := h.svc.Update(ctx, h.acc, a.ID, Update{SetTrigger: true, Trigger: &Trigger{Type: TriggerTagAdded, TagID: &other}}); !errors.As(err, &re) {
		t.Errorf("update to another account's tag: %v", err)
	}
}

// An account has at most Limit automations, in any state.
func TestLimit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if Limit("free") != 20 || Limit("paid") != 20 {
		t.Fatalf("limits %d %d", Limit("free"), Limit("paid"))
	}
	for i := range Limit("free") {
		if _, err := h.svc.Create(ctx, h.acc, fmt.Sprintf("A%d", i), nil, false); err != nil {
			t.Fatal(err)
		}
	}
	var le *LimitError
	if _, err := h.svc.Create(ctx, h.acc, "One more", nil, false); !errors.As(err, &le) || le.Limit != 20 || le.Count != 20 {
		t.Errorf("21st: %v", err)
	}
	if _, err := h.svc.Create(ctx, h.acc2, "Other account", nil, false); err != nil {
		t.Errorf("other account: %v", err)
	}
}

// Only a draft or paused automation can be deleted; an active one's
// published version shows as live.
func TestDeleteActive(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, err := h.svc.Create(ctx, h.acc, "Welcome", &Trigger{Type: TriggerSignedUp}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DB.Exec(ctx, `
		WITH v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) SELECT id, 1, draft, now() FROM automations WHERE id = $1)
		UPDATE automations SET status = 'active', live_version = 1, activated_at = now() WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	a, err = h.svc.Get(ctx, h.acc, a.ID)
	if err != nil || a.Live == nil || *a.LiveVersion != 1 || a.Live.Trigger.Type != TriggerSignedUp || a.ActivatedAt == nil {
		t.Fatalf("active: %+v %v", a, err)
	}
	if err := h.svc.Delete(ctx, h.acc, a.ID); !errors.Is(err, ErrActive) {
		t.Errorf("delete active: %v", err)
	}
	// Editing an active automation edits its draft; the live version stays.
	yes := true
	a, err = h.svc.Update(ctx, h.acc, a.ID, Update{Reentry: &yes})
	if err != nil || !a.Draft.Reentry || a.Live.Reentry {
		t.Errorf("edit active: %+v %v", a, err)
	}
	if _, err := h.svc.DB.Exec(ctx, `UPDATE automations SET status = 'paused', paused_reason = 'owner' WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Delete(ctx, h.acc, a.ID); err != nil {
		t.Errorf("delete paused: %v", err)
	}
	var n int
	if err := h.svc.DB.QueryRow(ctx, `SELECT count(*) FROM automation_versions WHERE automation_id = $1`, a.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("versions left: %d %v", n, err)
	}
}

// stepIDsColumn reads automations.step_ids.
func (h *harness) stepIDsColumn(t *testing.T, id string) []string {
	t.Helper()
	var ids []string
	if err := h.svc.DB.QueryRow(context.Background(), `SELECT step_ids FROM automations WHERE id = $1`, id).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	return ids
}

// MG-136: step operations change the draft at its draft_version, refuse a
// stale one, and record every step id they give, so none is reused.
func TestChangeSteps(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, err := h.svc.Create(ctx, h.acc, "Welcome", &Trigger{Type: TriggerSignedUp}, false)
	if err != nil {
		t.Fatal(err)
	}
	add := func(v int, step string, at Place) (*Automation, string, error) {
		var id string
		a, err := h.svc.ChangeSteps(ctx, h.acc, a.ID, v, func(d *Definition, used []string) error {
			s, err := d.AddStep(json.RawMessage(step), at, used)
			if s != nil {
				id = s.ID
			}
			return err
		})
		return a, id, err
	}
	a, send, err := add(1, `{"type":"send_email"}`, Place{})
	if err != nil || a.DraftVersion != 2 || len(a.Draft.Steps) != 1 || problemCodes(a.Problems()) != send+":missing_email" {
		t.Fatalf("add: %+v %v %v", a, err, problemCodes(a.Problems()))
	}
	var ve *VersionError
	if _, _, err := add(1, `{"type":"wait"}`, Place{}); !errors.As(err, &ve) || ve.Current != 2 {
		t.Errorf("stale draft_version: %v", err)
	}
	a, wait, err := add(2, `{"type":"wait","amount":1}`, Place{})
	if err != nil || a.DraftVersion != 3 {
		t.Fatal(err)
	}
	if got := h.stepIDsColumn(t, a.ID); strings.Join(got, " ") != send+" "+wait {
		t.Errorf("step_ids = %v", got)
	}

	// A refused change saves nothing; one that changes nothing keeps the
	// draft_version.
	if _, err := h.svc.ChangeSteps(ctx, h.acc, a.ID, 3, func(d *Definition, _ []string) error {
		return d.MoveStep(send, Place{After: "st_zzzzzz"})
	}); !isPlaceErr(err) {
		t.Errorf("bad move: %v", err)
	}
	a, err = h.svc.ChangeSteps(ctx, h.acc, a.ID, 3, func(d *Definition, _ []string) error {
		return d.MoveStep(send, Place{Path: PathTrigger})
	})
	if err != nil || a.DraftVersion != 3 {
		t.Errorf("a move to where it is: %d %v", a.DraftVersion, err)
	}

	// A removed step's id is kept, and the next step gets another.
	a, err = h.svc.ChangeSteps(ctx, h.acc, a.ID, 3, func(d *Definition, _ []string) error {
		_, err := d.RemoveStep(wait)
		return err
	})
	if err != nil || a.DraftVersion != 4 || len(a.Draft.Steps) != 1 {
		t.Fatalf("remove: %+v %v", a, err)
	}
	for v := 4; v < 14; v++ {
		var next string
		if a, next, err = add(v, `{"type":"wait"}`, Place{}); err != nil {
			t.Fatal(err)
		}
		if next == wait {
			t.Fatalf("%s given again", wait)
		}
	}
	if got := h.stepIDsColumn(t, a.ID); len(got) != 12 || got[1] != wait {
		t.Errorf("step_ids = %v", got)
	}
	if _, err := h.svc.ChangeSteps(ctx, h.acc2, a.ID, a.DraftVersion, func(*Definition, []string) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account's: %v", err)
	}
	if _, err := h.svc.ChangeSteps(ctx, h.acc, "nope", 1, func(*Definition, []string) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
	// A rename still doesn't count a draft version.
	name := "Welcome series"
	if b, err := h.svc.Update(ctx, h.acc, a.ID, Update{Name: &name}); err != nil || b.DraftVersion != a.DraftVersion {
		t.Errorf("rename: %v %v", b, err)
	}
}

// The whole draft is replaced at its draft_version; ids are kept, new
// steps get new ones, and a retired id is refused.
func TestReplaceDraft(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, h.acc, "vip")
	a, err := h.svc.Create(ctx, h.acc, "Welcome", &Trigger{Type: TriggerTagAdded, TagID: &vip}, false)
	if err != nil {
		t.Fatal(err)
	}
	d := mustParse(t, `{"trigger":{"type":"tag_added","tag_id":"`+vip+`"},"steps":[{"type":"wait","amount":1},
		{"type":"branch","condition":{"type":"has_tag","tag_id":"`+vip+`"},"yes":[{"id":"st_kept01","type":"add_tag","tag_id":"`+vip+`"}]}]}`)
	a, err = h.svc.ReplaceDraft(ctx, h.acc, a.ID, 1, d)
	if err != nil || a.DraftVersion != 2 || problemCodes(a.Problems()) != "" {
		t.Fatalf("replace: %+v %v", a, err)
	}
	ids := a.Draft.StepIDs()
	if len(ids) != 3 || ids[2] != "st_kept01" {
		t.Fatalf("ids %v", ids)
	}
	if got := h.stepIDsColumn(t, a.ID); strings.Join(got, " ") != strings.Join(ids, " ") {
		t.Errorf("step_ids = %v, want %v", got, ids)
	}
	var ve *VersionError
	if _, err := h.svc.ReplaceDraft(ctx, h.acc, a.ID, 1, d); !errors.As(err, &ve) {
		t.Errorf("stale: %v", err)
	}

	// The same document back saves nothing.
	raw, _ := json.Marshal(a.Draft)
	same, err := h.svc.ReplaceDraft(ctx, h.acc, a.ID, 2, mustParse(t, string(raw)))
	if err != nil || same.DraftVersion != 2 {
		t.Errorf("same draft: %v %v", same, err)
	}
	if got, _ := json.Marshal(same.Draft); string(got) != string(raw) {
		t.Errorf("draft changed:\n%s\n%s", got, raw)
	}

	// Without the if/else, its ids retire; bringing one back is refused.
	a, err = h.svc.ReplaceDraft(ctx, h.acc, a.ID, 2, mustParse(t, `{"trigger":{"type":"tag_added","tag_id":"`+vip+`"},"steps":[{"id":"`+ids[0]+`","type":"wait","amount":2}]}`))
	if err != nil || a.DraftVersion != 3 || len(a.Draft.Steps) != 1 {
		t.Fatalf("shorter: %v %v", a, err)
	}
	_, err = h.svc.ReplaceDraft(ctx, h.acc, a.ID, 3, mustParse(t, `{"steps":[{"id":"st_kept01","type":"wait"}]}`))
	var de *DefinitionError
	if !errors.As(err, &de) || de.Path != "steps[0].id" {
		t.Errorf("retired id: %v", err)
	}
	// A new trigger is checked; one kept as it is isn't, even with its tag
	// gone.
	other := h.tag(t, h.acc2, "x")
	var re *RefError
	if _, err := h.svc.ReplaceDraft(ctx, h.acc, a.ID, 3, mustParse(t, `{"trigger":{"type":"tag_removed","tag_id":"`+other+`"},"steps":[]}`)); !errors.As(err, &re) {
		t.Errorf("another account's tag: %v", err)
	}
	if _, err := h.svc.DB.Exec(ctx, `DELETE FROM tags WHERE id = $1`, vip); err != nil {
		t.Fatal(err)
	}
	a, err = h.svc.ReplaceDraft(ctx, h.acc, a.ID, 3, mustParse(t, `{"trigger":{"type":"tag_added","tag_id":"`+vip+`"},"steps":[]}`))
	if err != nil || a.DraftVersion != 4 || problemCodes(a.Problems()) != "trigger:tag_deleted" {
		t.Errorf("kept trigger with its tag gone: %v %v", a, err)
	}
}

// A deleted tag or field shows as a problem on the trigger or step that
// names it, as a segment shows a deleted tag.
func TestDeletedRefsAreProblems(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, gold := h.tag(t, h.acc, "vip"), h.tag(t, h.acc, "gold")
	var field, email string
	if err := h.svc.DB.QueryRow(ctx, `INSERT INTO contact_fields (account_id, name, key, created_at, updated_at) VALUES ($1, 'Plan', 'plan', now(), now()) RETURNING id`, h.acc).Scan(&field); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DB.QueryRow(ctx, `INSERT INTO emails (account_id, name, kind, document) VALUES ($1, 'Hi', 'html', '{"settings":{},"html":""}') RETURNING id`, h.acc).Scan(&email); err != nil {
		t.Fatal(err)
	}
	a, err := h.svc.Create(ctx, h.acc, "Welcome", &Trigger{Type: TriggerTagAdded, TagID: &vip}, false)
	if err != nil {
		t.Fatal(err)
	}
	a, err = h.svc.ReplaceDraft(ctx, h.acc, a.ID, 1, mustParse(t, `{"trigger":{"type":"tag_added","tag_id":"`+vip+`"},"steps":[
		{"id":"st_aaaaaa","type":"send_email","email_id":"`+email+`"},
		{"id":"st_bbbbbb","type":"add_tag","tag_id":"`+gold+`"},
		{"id":"st_cccccc","type":"branch","condition":{"type":"field_set","field_id":"`+field+`"}}]}`))
	if err != nil || problemCodes(a.Problems()) != "" {
		t.Fatalf("complete: %v %v", err, problemCodes(a.Problems()))
	}
	for _, q := range []struct{ sql, id string }{{`DELETE FROM tags WHERE id = $1`, vip}, {`DELETE FROM tags WHERE id = $1`, gold}, {`DELETE FROM contact_fields WHERE id = $1`, field}} {
		if _, err := h.svc.DB.Exec(ctx, q.sql, q.id); err != nil {
			t.Fatal(err)
		}
	}
	want := "trigger:tag_deleted st_bbbbbb:tag_deleted st_cccccc:field_deleted"
	got, err := h.svc.Get(ctx, h.acc, a.ID)
	if err != nil || problemCodes(got.Problems()) != want {
		t.Errorf("get: %v %v", err, problemCodes(got.Problems()))
	}
	list, err := h.svc.List(ctx, h.acc, "", nil, 10)
	if err != nil || len(list) != 1 || problemCodes(list[0].Problems()) != want {
		t.Errorf("list: %v", err)
	}
}
