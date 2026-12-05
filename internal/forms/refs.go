package forms

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// querier is a pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// checkRefs checks that each field and hidden block names one of the
// account's contact fields, and each tag choice one of its tags, and fills
// in the labels left empty: a field's name, a tag's name. It locks the
// fields and tags it reads until the transaction ends, so deleting one
// waits for the save and then sees the form use it.
func checkRefs(ctx context.Context, tx pgx.Tx, accountID string, blocks []Block) error {
	var keys, tagIDs []string
	for _, b := range blocks {
		switch b.Type {
		case BlockField, BlockHidden:
			keys = append(keys, b.Key)
		case BlockTagChoices:
			for _, c := range b.Choices {
				tagIDs = append(tagIDs, strings.ToLower(c.TagID))
			}
		}
	}
	fieldNames, err := names(ctx, tx, `SELECT key, name FROM contact_fields WHERE account_id = $1 AND key = ANY($2) FOR SHARE`, accountID, keys)
	if err != nil {
		return err
	}
	tagNames, err := names(ctx, tx, `SELECT id::text, name FROM tags WHERE account_id = $1 AND id::text = ANY($2) FOR SHARE`, accountID, tagIDs)
	if err != nil {
		return err
	}
	for i := range blocks {
		b := &blocks[i]
		path := fmt.Sprintf("blocks[%d]", i)
		switch b.Type {
		case BlockField, BlockHidden:
			name, ok := fieldNames[b.Key]
			if !ok {
				return &RefError{Field: path + ".key", Kind: "field", Ref: b.Key}
			}
			if b.Type == BlockField && b.Label == "" {
				b.Label = cut(name, MaxLabelChars)
			}
		case BlockTagChoices:
			for j := range b.Choices {
				c := &b.Choices[j]
				name, ok := tagNames[strings.ToLower(c.TagID)]
				if !ok {
					return &RefError{Field: fmt.Sprintf("%s.choices[%d].tag_id", path, j), Kind: "tag", Ref: c.TagID}
				}
				c.TagID = strings.ToLower(c.TagID)
				if c.Label == "" {
					c.Label = cut(name, MaxLabelChars)
				}
			}
		}
	}
	return nil
}

// names runs a query of (id, name) rows for the account and refs, keyed by
// id; none when there are no refs.
func names(ctx context.Context, q querier, sql, accountID string, refs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(refs) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, sql, accountID, refs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

// dropGoneTags takes deleted tags off the forms' tag choices: a tag the
// account no longer has drops off, and a block left with none is a
// problem the form lists (tag_choices_empty) until it's fixed.
func dropGoneTags(ctx context.Context, q querier, fs []*Form) error {
	var ids []string
	for _, f := range fs {
		for _, b := range f.Blocks {
			for _, c := range b.Choices {
				ids = append(ids, c.TagID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := q.Query(ctx, `SELECT account_id::text, id::text FROM tags WHERE id::text = ANY($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var account, id string
		if err := rows.Scan(&account, &id); err != nil {
			return err
		}
		have[account+"/"+id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range fs {
		for i := range f.Blocks {
			b := &f.Blocks[i]
			if b.Type != BlockTagChoices {
				continue
			}
			kept := b.Choices[:0]
			for _, c := range b.Choices {
				if have[f.AccountID+"/"+c.TagID] {
					kept = append(kept, c)
				}
			}
			b.Choices = kept
		}
	}
	return nil
}
