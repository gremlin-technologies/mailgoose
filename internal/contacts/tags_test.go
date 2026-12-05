package contacts

import (
	"context"
	"errors"
	"testing"
)

func (h *harness) tag(t *testing.T, name string) *Tag {
	t.Helper()
	tg, err := h.svc.CreateTag(context.Background(), h.acc, name)
	if err != nil {
		t.Fatalf("create tag %s: %v", name, err)
	}
	return tg
}

func tagNames(c *Contact) []string {
	out := []string{}
	for _, t := range c.Tags {
		out = append(out, t.Name)
	}
	return out
}

func TestTagCreateRenameList(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, " VIP ")
	if vip.Name != "VIP" || vip.Contacts != 0 {
		t.Errorf("tag = %+v", vip)
	}
	if _, err := h.svc.CreateTag(ctx, h.acc, "vip"); !errors.Is(err, ErrTagExists) {
		t.Errorf("same name, other case: %v", err)
	}
	if _, err := h.svc.CreateTag(ctx, h.acc2, "vip"); err != nil {
		t.Errorf("other account: %v", err)
	}
	for _, bad := range []string{"", "  ", "a,b", "a\nb", string(make([]byte, MaxTagNameLen+1))} {
		if _, err := h.svc.CreateTag(ctx, h.acc, bad); code(err) != "invalid_tag_name" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	news := h.tag(t, "newsletter")
	h.tag(t, "Alpha")
	if _, err := h.svc.RenameTag(ctx, h.acc, news.ID, "VIP"); !errors.Is(err, ErrTagExists) {
		t.Errorf("rename onto existing: %v", err)
	}
	r, err := h.svc.RenameTag(ctx, h.acc, news.ID, "Weekly")
	if err != nil || r.Name != "Weekly" {
		t.Errorf("rename: %+v %v", r, err)
	}
	if _, err := h.svc.RenameTag(ctx, h.acc2, news.ID, "x"); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("rename from other account: %v", err)
	}

	var names []string
	var after *TagCursor
	for {
		page, err := h.svc.ListTags(ctx, h.acc, "", after, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, tg := range page {
			names = append(names, tg.Name)
		}
		if len(page) < 2 {
			break
		}
		last := page[len(page)-1]
		after = &TagCursor{Name: last.Name, ID: last.ID}
	}
	if len(names) != 3 || names[0] != "Alpha" || names[1] != "VIP" || names[2] != "Weekly" {
		t.Errorf("list = %v", names)
	}
	if one, err := h.svc.ListTags(ctx, h.acc, "weekly", nil, 10); err != nil || len(one) != 1 || one[0].ID != news.ID {
		t.Errorf("by name: %v %v", one, err)
	}
}

func TestTagOneAndManyContacts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, "vip")
	pat := h.add(t, "pat@example.com", "")
	sam := h.add(t, "sam@example.org", StatusUnconfirmed)
	lee := h.add(t, "lee@example.org", "")
	other, err := h.svc.Create(ctx, h.acc2, CreateInput{Email: "pat@example.com"})
	if err != nil {
		t.Fatal(err)
	}

	// One contact.
	ch, err := h.svc.TagContacts(ctx, h.acc, vip.ID, Selection{IDs: []string{pat.ID}}, FromAPI)
	if err != nil || ch.Matched != 1 || ch.Changed != 1 {
		t.Fatalf("tag one: %+v %v", ch, err)
	}
	if c, _ := h.svc.Get(ctx, h.acc, pat.ID); len(c.Tags) != 1 || c.Tags[0].ID != vip.ID || c.Tags[0].Name != "vip" {
		t.Errorf("pat's tags = %+v", c.Tags)
	}
	// Ids of other accounts are skipped; tagging twice changes nothing.
	ch, err = h.svc.TagContacts(ctx, h.acc, vip.ID, Selection{IDs: []string{pat.ID, sam.ID, other.ID}}, FromAPI)
	if err != nil || ch.Matched != 2 || ch.Changed != 1 {
		t.Errorf("tag ids: %+v %v", ch, err)
	}
	// By filter.
	ch, err = h.svc.TagContacts(ctx, h.acc, vip.ID, Selection{Filter: &Filter{Email: "example.org"}}, FromAPI)
	if err != nil || ch.Matched != 2 || ch.Changed != 1 {
		t.Errorf("tag by filter: %+v %v", ch, err)
	}
	if got, _ := h.svc.List(ctx, h.acc, Filter{TagID: vip.ID}, nil, 10); len(got) != 3 {
		t.Errorf("list by tag = %d", len(got))
	}
	if tg, _ := h.svc.GetTag(ctx, h.acc, vip.ID); tg.Contacts != 3 {
		t.Errorf("tag count = %d", tg.Contacts)
	}
	ch, err = h.svc.UntagContacts(ctx, h.acc, vip.ID, Selection{Filter: &Filter{Status: StatusUnconfirmed}}, FromAPI)
	if err != nil || ch.Matched != 1 || ch.Changed != 1 {
		t.Errorf("untag by filter: %+v %v", ch, err)
	}
	ch, err = h.svc.UntagContacts(ctx, h.acc, vip.ID, Selection{IDs: []string{sam.ID, lee.ID}}, FromAPI)
	if err != nil || ch.Matched != 2 || ch.Changed != 1 {
		t.Errorf("untag ids: %+v %v", ch, err)
	}
	if c, _ := h.svc.Get(ctx, h.acc, other.ID); c != nil {
		t.Error("other account's contact visible")
	}
	if c, _ := h.svc.Get(ctx, h.acc2, other.ID); len(c.Tags) != 0 {
		t.Errorf("other account's contact tagged: %v", tagNames(c))
	}

	for _, sel := range []Selection{{}, {IDs: []string{}}, {IDs: []string{"x"}}, {IDs: []string{pat.ID}, Filter: &Filter{}}, {IDs: make([]string, MaxBulkIDs+1)}} {
		if _, err := h.svc.TagContacts(ctx, h.acc, vip.ID, sel, FromAPI); code(err) != "invalid_selection" {
			t.Errorf("%+v: %v", sel, err)
		}
	}
	if _, err := h.svc.TagContacts(ctx, h.acc2, vip.ID, Selection{IDs: []string{other.ID}}, FromAPI); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("tag of other account: %v", err)
	}
	// An empty filter is every contact.
	if ch, err := h.svc.TagContacts(ctx, h.acc, vip.ID, Selection{Filter: &Filter{}}, FromAPI); err != nil || ch.Matched != 3 {
		t.Errorf("empty filter: %+v %v", ch, err)
	}
}

func TestDeleteTagRemovesItFromContacts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, keep := h.tag(t, "vip"), h.tag(t, "keep")
	pat := h.add(t, "pat@example.com", "")
	sam := h.add(t, "sam@example.com", "")
	for _, tg := range []*Tag{vip, keep} {
		if _, err := h.svc.TagContacts(ctx, h.acc, tg.ID, Selection{IDs: []string{pat.ID, sam.ID}}, FromAPI); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.DeleteTag(ctx, h.acc2, vip.ID); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("delete from other account: %v", err)
	}
	d, err := h.svc.DeleteTag(ctx, h.acc, vip.ID)
	if err != nil || d.ContactsUntagged != 2 || d.CampaignsUpdated != 0 {
		t.Fatalf("delete = %+v %v", d, err)
	}
	if c, _ := h.svc.Get(ctx, h.acc, pat.ID); len(c.Tags) != 1 || c.Tags[0].Name != "keep" {
		t.Errorf("pat's tags = %v", tagNames(c))
	}
	if _, err := h.svc.GetTag(ctx, h.acc, vip.ID); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("get after delete: %v", err)
	}
	// Deleting a contact takes it off its tags.
	if err := h.svc.Delete(ctx, h.acc, sam.ID); err != nil {
		t.Fatal(err)
	}
	if tg, _ := h.svc.GetTag(ctx, h.acc, keep.ID); tg.Contacts != 1 {
		t.Errorf("keep count = %d", tg.Contacts)
	}
}

// MG-147: a preview says what a bulk tag change would do and which active
// automations it would start, for how many contacts, changing nothing.
func TestPreviewTagChange(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, news := h.tag(t, "vip").ID, h.tag(t, "news").ID
	pat := h.add(t, "pat@example.com", StatusSubscribed)
	sam := h.add(t, "sam@example.com", StatusSubscribed)
	lee := h.add(t, "lee@example.com", StatusUnconfirmed)
	kim := h.add(t, "kim@example.com", StatusSubscribed)
	if _, err := h.svc.TagContacts(ctx, h.acc, vip, Selection{IDs: []string{kim.ID}}, FromApp); err != nil {
		t.Fatal(err)
	}
	h.takeEvents(t)
	welcome := h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	again := h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "paused", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "draft", "null", tagTrigger("tag_added", vip))
	h.automation(t, h.acc, "active", tagTrigger("tag_removed", vip), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_added", news), "null")
	if _, err := h.svc.DB.Exec(ctx, `UPDATE automation_versions SET definition = jsonb_set(definition, '{reentry}', 'true') WHERE automation_id = $1`, again); err != nil {
		t.Fatal(err)
	}
	// Sam went through both before; the run in "again" ended, so it may start again there.
	for _, a := range []string{welcome, again} {
		if _, err := h.svc.DB.Exec(ctx, `INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, started_at, ended_at)
			VALUES ($1, $2, $3, 1, 'completed', now(), now())`, h.acc, a, sam.ID); err != nil {
			t.Fatal(err)
		}
	}
	var names = map[string]string{}
	rows, _ := h.svc.DB.Query(ctx, `SELECT id::text, name FROM automations WHERE account_id = $1`, h.acc)
	for rows.Next() {
		var id, name string
		_ = rows.Scan(&id, &name)
		names[id] = name
	}
	rows.Close()

	ids := []string{pat.ID, sam.ID, lee.ID, kim.ID}
	p, err := h.svc.PreviewTagChange(ctx, h.acc, vip, Selection{IDs: ids}, true)
	if err != nil {
		t.Fatal(err)
	}
	// Kim has the tag; Lee is unconfirmed; Sam went through "welcome" already.
	if p.Matched != 4 || p.Changed != 3 || len(p.Automations) != 2 {
		t.Fatalf("preview = %+v", p)
	}
	got := map[string]int{}
	for _, a := range p.Automations {
		if a.Name != names[a.ID] {
			t.Errorf("automation %s named %q, want %q", a.ID, a.Name, names[a.ID])
		}
		got[a.ID] = a.Contacts
	}
	if got[welcome] != 1 || got[again] != 2 {
		t.Errorf("starts = %v, want welcome 1 (pat), again 2 (pat, sam)", got)
	}

	// Removing the tag: only Kim has it, and one automation watches for that.
	p, err = h.svc.PreviewTagChange(ctx, h.acc, vip, Selection{IDs: ids}, false)
	if err != nil || p.Matched != 4 || p.Changed != 1 || len(p.Automations) != 1 || p.Automations[0].Contacts != 1 {
		t.Fatalf("remove preview = %+v, %v", p, err)
	}

	// No automation watches for it: an empty list, not nil.
	p, err = h.svc.PreviewTagChange(ctx, h.acc, news, Selection{Filter: &Filter{}}, false)
	if err != nil || p.Matched != 4 || p.Changed != 0 || p.Automations == nil || len(p.Automations) != 0 {
		t.Fatalf("news preview = %+v, %v", p, err)
	}

	// Nothing changed: no tags, no events.
	if c, _ := h.svc.Get(ctx, h.acc, pat.ID); len(c.Tags) != 0 {
		t.Errorf("pat's tags = %v", tagNames(c))
	}
	h.wantEvents(t, "preview")

	if _, err := h.svc.PreviewTagChange(ctx, h.acc2, vip, Selection{IDs: ids}, true); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("other account's tag: %v", err)
	}
	if _, err := h.svc.PreviewTagChange(ctx, h.acc, vip, Selection{}, true); code(err) != "invalid_selection" {
		t.Errorf("empty selection: %v", err)
	}
}
