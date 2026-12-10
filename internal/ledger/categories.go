// SPDX-License-Identifier: AGPL-3.0-or-later

package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/tvjay/keepledger/internal/audit"
)

// Category is an income or expense category. Categories nest; FullName
// joins the path Quicken-style, e.g. "Auto:Fuel".
type Category struct {
	ID       int64  `json:"id"`
	ParentID *int64 `json:"parent_id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	TaxLine  string `json:"tax_line"`
	Hidden   bool   `json:"hidden"`
	// TaxDeductible makes transactions in this category tax deductible by
	// default (the web UI checks the transaction's box when it is chosen).
	TaxDeductible bool   `json:"tax_deductible"`
	FullName      string `json:"full_name"`
}

// Categories returns every category, sorted by full name.
func (s *Store) Categories(ctx context.Context) ([]Category, error) {
	return listCategories(ctx, s.db)
}

func listCategories(ctx context.Context, q queryer) ([]Category, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, parent_id, name, kind, tax_line, hidden, tax_deductible FROM categories`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cats := []Category{}
	for rows.Next() {
		var c Category
		var parent sql.NullInt64
		if err := rows.Scan(&c.ID, &parent, &c.Name, &c.Kind, &c.TaxLine, &c.Hidden, &c.TaxDeductible); err != nil {
			return nil, err
		}
		c.ParentID = ptrID(parent)
		cats = append(cats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byID := make(map[int64]*Category, len(cats))
	for i := range cats {
		byID[cats[i].ID] = &cats[i]
	}
	for i := range cats {
		cats[i].FullName = fullName(byID, &cats[i])
	}
	sort.Slice(cats, func(i, j int) bool {
		return strings.ToLower(cats[i].FullName) < strings.ToLower(cats[j].FullName)
	})
	return cats, nil
}

func fullName(byID map[int64]*Category, c *Category) string {
	parts := []string{c.Name}
	seen := map[int64]bool{c.ID: true}
	for p := c.ParentID; p != nil; {
		parent, ok := byID[*p]
		if !ok || seen[parent.ID] {
			break
		}
		seen[parent.ID] = true
		parts = append([]string{parent.Name}, parts...)
		p = parent.ParentID
	}
	return strings.Join(parts, ":")
}

func getCategory(ctx context.Context, q queryer, id int64) (Category, error) {
	cats, err := listCategories(ctx, q)
	if err != nil {
		return Category{}, err
	}
	for _, c := range cats {
		if c.ID == id {
			return c, nil
		}
	}
	return Category{}, ErrNotFound
}

// normalizeCategory validates c and, for a subcategory, copies the
// parent's kind. id is c's own ID when updating (0 when creating).
func normalizeCategory(ctx context.Context, q queryer, c *Category) error {
	var err error
	if c.Name, err = cleanText("name", c.Name, 100); err != nil {
		return err
	}
	if c.Name == "" {
		return inputErr("category name is required")
	}
	if strings.Contains(c.Name, ":") {
		return inputErr("category names can't contain ':' (it separates subcategories)")
	}
	if c.TaxLine, err = cleanText("tax line", c.TaxLine, 100); err != nil {
		return err
	}
	if c.ParentID != nil {
		parent, err := getCategory(ctx, q, *c.ParentID)
		if errors.Is(err, ErrNotFound) {
			return inputErr("parent category does not exist")
		}
		if err != nil {
			return err
		}
		c.Kind = parent.Kind
		// The new parent must not be c itself or one of c's descendants.
		if c.ID != 0 {
			cats, err := listCategories(ctx, q)
			if err != nil {
				return err
			}
			byID := map[int64]*Category{}
			for i := range cats {
				byID[cats[i].ID] = &cats[i]
			}
			for p := c.ParentID; p != nil; {
				if *p == c.ID {
					return inputErr("a category can't be inside itself")
				}
				next, ok := byID[*p]
				if !ok {
					break
				}
				p = next.ParentID
			}
		}
	}
	if c.Kind != KindIncome && c.Kind != KindExpense {
		return inputErr("category kind must be %q or %q", KindIncome, KindExpense)
	}

	var taken bool
	if err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM categories WHERE ifnull(parent_id, 0) = ? AND name = ? COLLATE NOCASE AND id <> ?)`,
		derefOr(c.ParentID, 0), c.Name, c.ID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return inputErr("category %q already exists there", c.Name)
	}
	return nil
}

func derefOr(p *int64, def int64) int64 {
	if p == nil {
		return def
	}
	return *p
}

// CreateCategory adds a category.
func (s *Store) CreateCategory(ctx context.Context, actor audit.Actor, c Category) (Category, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Category{}, err
	}
	defer tx.Rollback()
	c.ID = 0
	if err := normalizeCategory(ctx, tx, &c); err != nil {
		return Category{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO categories (parent_id, name, kind, tax_line, hidden, tax_deductible) VALUES (?, ?, ?, ?, ?, ?)`,
		nullableID(c.ParentID), c.Name, c.Kind, c.TaxLine, c.Hidden, c.TaxDeductible)
	if err != nil {
		return Category{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Category{}, err
	}
	created, err := getCategory(ctx, tx, id)
	if err != nil {
		return Category{}, err
	}
	if err := audit.Record(ctx, tx, actor, "create", "category", id, nil, created); err != nil {
		return Category{}, err
	}
	return created, tx.Commit()
}

// UpdateCategory renames, moves, or changes a category. Changing a
// top-level category's kind also changes its subcategories. Making it tax
// deductible marks the transactions already in it; unmaking it leaves them,
// as some may have been marked by hand.
func (s *Store) UpdateCategory(ctx context.Context, actor audit.Actor, c Category) (Category, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Category{}, err
	}
	defer tx.Rollback()
	before, err := getCategory(ctx, tx, c.ID)
	if err != nil {
		return Category{}, err
	}
	if err := normalizeCategory(ctx, tx, &c); err != nil {
		return Category{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE categories SET parent_id = ?, name = ?, kind = ?, tax_line = ?, hidden = ?, tax_deductible = ? WHERE id = ?`,
		nullableID(c.ParentID), c.Name, c.Kind, c.TaxLine, c.Hidden, c.TaxDeductible, c.ID); err != nil {
		return Category{}, err
	}
	// Keep the whole subtree the same kind.
	if _, err := tx.ExecContext(ctx, `
		WITH RECURSIVE sub(id) AS (
			SELECT id FROM categories WHERE parent_id = ?
			UNION SELECT c.id FROM categories c JOIN sub ON c.parent_id = sub.id
		)
		UPDATE categories SET kind = ? WHERE id IN (SELECT id FROM sub)`, c.ID, c.Kind); err != nil {
		return Category{}, err
	}
	after, err := getCategory(ctx, tx, c.ID)
	if err != nil {
		return Category{}, err
	}
	if after.TaxDeductible && !before.TaxDeductible {
		if err := markDeductible(ctx, tx, actor, c.ID); err != nil {
			return Category{}, err
		}
	}
	if err := audit.Record(ctx, tx, actor, "update", "category", c.ID, before, after); err != nil {
		return Category{}, err
	}
	return after, tx.Commit()
}

// DeleteCategory removes a category and all its subcategories, as long as
// no transaction uses any of them. It returns how many subcategories went
// with it. Each deletion is recorded in the audit log.
func (s *Store) DeleteCategory(ctx context.Context, actor audit.Actor, id int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cats, err := listCategories(ctx, tx)
	if err != nil {
		return 0, err
	}
	byID := map[int64]Category{}
	children := map[int64][]int64{}
	for _, c := range cats {
		byID[c.ID] = c
		if c.ParentID != nil {
			children[*c.ParentID] = append(children[*c.ParentID], c.ID)
		}
	}
	root, ok := byID[id]
	if !ok {
		return 0, ErrNotFound
	}
	// The branch, parents before children.
	branch := []int64{id}
	for i := 0; i < len(branch); i++ {
		branch = append(branch, children[branch[i]]...)
	}

	var used []string
	for _, cid := range branch {
		var inUse bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM postings WHERE category_id = ?)`, cid).Scan(&inUse); err != nil {
			return 0, err
		}
		if inUse {
			used = append(used, byID[cid].FullName)
		}
	}
	if len(used) > 0 {
		names := strings.Join(used, ", ")
		if len(used) > 3 {
			names = strings.Join(used[:3], ", ") + fmt.Sprintf(" and %d more", len(used)-3)
		}
		if len(used) == 1 && used[0] == root.FullName {
			return 0, inputErr("%q is used by transactions, so it can't be deleted; hide it instead, or move its transactions to another category first", root.FullName)
		}
		return 0, inputErr("can't delete %q: transactions use %s; hide it instead, or move those transactions to other categories first", root.FullName, names)
	}

	// Children before parents: a parent link can't point at a deleted row.
	for i := len(branch) - 1; i >= 0; i-- {
		cid := branch[i]
		if _, err := tx.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, cid); err != nil {
			return 0, err
		}
		if err := audit.Record(ctx, tx, actor, "delete", "category", cid, byID[cid], nil); err != nil {
			return 0, err
		}
	}
	return len(branch) - 1, tx.Commit()
}

// markDeductible marks every transaction with a line in the category as tax
// deductible.
func markDeductible(ctx context.Context, tx *sql.Tx, actor audit.Actor, categoryID int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM transactions WHERE tax_deductible = 0
		AND id IN (SELECT transaction_id FROM postings WHERE category_id = ?) ORDER BY id`, categoryID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	lock, err := lockedThrough(ctx, tx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		before, err := getTransaction(ctx, tx, id)
		if err != nil {
			return err
		}
		if openAfter(lock, before.Date) != nil {
			continue // in a closed period
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE transactions SET tax_deductible = 1, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`, id); err != nil {
			return err
		}
		after := before
		after.TaxDeductible = true
		if err := audit.Record(ctx, tx, actor, "update", "transaction", id, before, after); err != nil {
			return err
		}
	}
	return nil
}

func categoryExists(ctx context.Context, q queryer, id int64) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM categories WHERE id = ?)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return inputErr("category %d does not exist", id)
	}
	return nil
}
