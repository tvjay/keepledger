// SPDX-License-Identifier: AGPL-3.0-or-later

package qif

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Named is a parsed file with the name it was uploaded under.
type Named struct {
	Name string
	File *File
}

// Merge combines several exports into one, as if Quicken had exported
// them together. Some Quicken editions can only export one account at a
// time; importing the files together lets a transfer between two of them be
// recognized as one transfer instead of two.
//
// Accounts are matched by name (an account a file never named takes the
// file's name, "Savings.QIF" -> "Savings"), category lists are combined,
// and warnings are prefixed with their file's name. It refuses an account
// whose transactions appear in more than one file, which would import them
// twice.
func Merge(files []Named) (*File, error) {
	out := &File{}
	byName := map[string]*Account{}
	from := map[string]string{} // lower-case account name -> file holding its transactions
	cats := map[string]bool{}
	classes := map[string]bool{}
	for _, nf := range files {
		f := nf.File
		for _, a := range f.Accounts {
			name := a.Name
			if a.Unnamed {
				base := filepath.Base(strings.ReplaceAll(nf.Name, `\`, "/"))
				name = strings.TrimSuffix(base, filepath.Ext(base))
				out.Warnings = append(out.Warnings, fmt.Sprintf(
					"%s: the file doesn't name its account; using the file name %q (tick Account list when exporting)", nf.Name, name))
			}
			key := strings.ToLower(name)
			m, ok := byName[key]
			if !ok {
				m = &Account{Name: name}
				byName[key] = m
				out.Accounts = append(out.Accounts, m)
			}
			if m.Type == "" {
				m.Type = a.Type
			}
			if m.Description == "" {
				m.Description = a.Description
			}
			if len(a.Transactions) > 0 || a.InvestmentRecords > 0 {
				if prev, dup := from[key]; dup {
					return nil, fmt.Errorf("account %q has transactions in both %s and %s; select each account's export once", name, prev, nf.Name)
				}
				from[key] = nf.Name
			}
			m.Transactions = append(m.Transactions, a.Transactions...)
			m.InvestmentRecords += a.InvestmentRecords
		}
		for _, c := range f.Categories {
			if key := strings.ToLower(c.Name); !cats[key] {
				cats[key] = true
				out.Categories = append(out.Categories, c)
			}
		}
		for _, c := range f.Classes {
			if key := strings.ToLower(c); !classes[key] {
				classes[key] = true
				out.Classes = append(out.Classes, c)
			}
		}
		// Each export repeats these lists, so the largest is the count.
		out.Memorized = max(out.Memorized, f.Memorized)
		out.Securities = max(out.Securities, f.Securities)
		out.Prices = max(out.Prices, f.Prices)
		for _, w := range f.Warnings {
			if len(files) > 1 {
				w = nf.Name + ": " + w
			}
			out.Warnings = append(out.Warnings, w)
		}
	}
	return out, nil
}
