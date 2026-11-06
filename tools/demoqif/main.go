// SPDX-License-Identifier: AGPL-3.0-or-later

// Command demoqif writes a made-up Quicken QIF export, for trying
// keepledger with realistic-looking data. Nothing in it is real.
//
//	go run ./tools/demoqif > demo.qif
//	go run ./tools/demoqif -months 36 -seed 7 > demo.qif
//
// Like a real Quicken export, every transfer is written into both accounts.
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"strings"
	"time"
)

type split struct {
	cat    string
	memo   string
	amount int64
}

type txn struct {
	date    time.Time
	amount  int64
	cleared string
	num     string
	payee   string
	memo    string
	cat     string
	splits  []split
}

type account struct {
	name, qifType string
	txns          []txn
}

var (
	months = flag.Int("months", 24, "months of history, ending this month")
	seed   = flag.Uint64("seed", 42, "random seed (same seed, same file)")
)

var (
	r     *rand.Rand
	today time.Time
	accts = map[string]*account{}
	order []string
)

func acct(name, typ string) *account {
	a := &account{name: name, qifType: typ}
	accts[name] = a
	order = append(order, name)
	return a
}

// status: reconciled if over 45 days old, cleared if over a week, else not.
func status(d time.Time) string {
	age := today.Sub(d).Hours() / 24
	switch {
	case age > 45:
		return "X"
	case age > 7:
		return "*"
	}
	return ""
}

// vary returns base cents +/- pct percent, rounded to cents.
func vary(base int64, pct float64) int64 {
	f := 1 + (r.Float64()*2-1)*pct/100
	return int64(float64(base) * f)
}

func add(a string, t txn) {
	if t.date.After(today) {
		return
	}
	if t.cleared == "" {
		t.cleared = status(t.date)
	}
	accts[a].txns = append(accts[a].txns, t)
}

// transfer records money moving from one account to another, in both.
func transfer(from, to string, d time.Time, amount int64, payee, memo string) {
	add(from, txn{date: d, amount: -amount, payee: payee, memo: memo, cat: "[" + to + "]"})
	add(to, txn{date: d, amount: amount, payee: payee, memo: memo, cat: "[" + from + "]"})
}

func main() {
	flag.Parse()
	r = rand.New(rand.NewPCG(*seed, *seed^0x9e3779b97f4a7c15))
	now := time.Now()
	today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(*months - 1), 0)

	acct("Everyday Checking", "Bank")
	acct("High-Yield Savings", "Bank")
	acct("Rewards Visa", "CCard")
	acct("Cash", "Cash")
	acct("Car Loan", "Oth L")
	acct("House", "Oth A")
	brokerage := acct("Brokerage", "Invst")

	open := start.AddDate(0, 0, -1)
	add("Everyday Checking", txn{date: open, amount: 384217, cleared: "X", payee: "Opening Balance", cat: "[Everyday Checking]"})
	add("High-Yield Savings", txn{date: open, amount: 1850000, cleared: "X", payee: "Opening Balance", cat: "[High-Yield Savings]"})
	add("Rewards Visa", txn{date: open, amount: -112408, cleared: "X", payee: "Opening Balance", cat: "[Rewards Visa]"})
	add("Cash", txn{date: open, amount: 12000, cleared: "X", payee: "Opening Balance", cat: "[Cash]"})
	add("Car Loan", txn{date: open, amount: -1640000, cleared: "X", payee: "Opening Balance", cat: "[Car Loan]"})
	add("House", txn{date: open, amount: 31500000, cleared: "X", payee: "Opening Balance", cat: "[House]"})

	check := 2101
	loan := int64(1640000)
	grocers := []string{"Kroger", "Aldi", "Meijer", "Whole Foods"}
	restaurants := []string{"Skyline Chili", "Chipotle", "Panera Bread", "Local Diner", "Pho House", "Pizza Place"}
	stations := []string{"Speedway", "Shell", "BP", "Marathon"}
	shops := []string{"Target", "Amazon", "Home Depot", "Best Buy", "Costco"}

	for m := 0; m < *months; m++ {
		ms := start.AddDate(0, m, 0)
		day := func(d int) time.Time { return ms.AddDate(0, 0, d-1) }

		// Paychecks on the 1st and 15th, gross pay split into deductions.
		for _, d := range []int{1, 15} {
			gross := int64(312500)
			fed, ss, med, state, ret := vary(41000, 2), gross*62/1000, gross*145/10000, vary(9800, 2), gross*6/100
			net := gross - fed - ss - med - state - ret
			add("Everyday Checking", txn{date: day(d), amount: net, payee: "Acme Widgets Payroll", memo: "Paycheck",
				splits: []split{
					{"Salary", "Gross pay", gross},
					{"Taxes:Federal Income", "", -fed},
					{"Taxes:Social Security", "", -ss},
					{"Taxes:Medicare", "", -med},
					{"Taxes:State Income", "", -state},
					{"[Brokerage]", "401(k) contribution", -ret},
				}})
			add("Brokerage", txn{date: day(d), amount: ret, payee: "Acme Widgets Payroll", memo: "401(k) contribution", cat: "[Everyday Checking]"})
		}

		// Mortgage-free household: property tax twice a year, insurance yearly.
		if ms.Month() == time.February || ms.Month() == time.July {
			add("Everyday Checking", txn{date: day(20), amount: -186250, num: fmt.Sprint(check), payee: "Hamilton County Treasurer", cat: "Taxes:Property"})
			check++
		}
		if ms.Month() == time.April {
			add("Everyday Checking", txn{date: day(5), amount: -142000, payee: "State Farm", memo: "Homeowners policy", cat: "Home:Insurance"})
		}

		// Car loan: payment split into interest and principal.
		interest := loan * 59 / 1000 / 12
		principal := int64(38500) - interest
		if principal > loan {
			principal = loan
		}
		if principal > 0 {
			loan -= principal
			add("Everyday Checking", txn{date: day(10), amount: -(interest + principal), payee: "Auto Finance Co", memo: "Car payment",
				splits: []split{
					{"Auto:Loan Interest", "", -interest},
					{"[Car Loan]", "Principal", -principal},
				}})
			add("Car Loan", txn{date: day(10), amount: principal, payee: "Auto Finance Co", memo: "Principal", cat: "[Everyday Checking]"})
		}

		// Utilities and bills from checking.
		elec := vary(9800, 25)
		if ms.Month() >= 6 && ms.Month() <= 8 {
			elec += 6000
		}
		gas := vary(4500, 30)
		if ms.Month() <= 2 || ms.Month() == 12 {
			gas += 9000
		}
		add("Everyday Checking", txn{date: day(12), amount: -elec, payee: "Duke Energy", cat: "Utilities:Electric"})
		add("Everyday Checking", txn{date: day(14), amount: -gas, payee: "CenterPoint Energy", cat: "Utilities:Gas"})
		add("Everyday Checking", txn{date: day(18), amount: -vary(6400, 15), payee: "Cincinnati Water Works", cat: "Utilities:Water"})
		add("Everyday Checking", txn{date: day(3), amount: -7999, payee: "Spectrum", cat: "Utilities:Internet"})
		add("Everyday Checking", txn{date: day(22), amount: -8540, payee: "Verizon Wireless", cat: "Utilities:Phone"})
		add("Everyday Checking", txn{date: day(7), amount: -11800, payee: "Progressive", memo: "Auto policy", cat: "Auto:Insurance"})

		// Monthly savings transfer and interest.
		transfer("Everyday Checking", "High-Yield Savings", day(16), 50000, "Transfer to savings", "")
		add("High-Yield Savings", txn{date: day(28), amount: vary(7800, 10), payee: "Interest", cat: "Interest Income"})

		// Card spending: groceries, dining, fuel, shopping, subscriptions.
		var cardTotal int64
		card := func(d time.Time, amount int64, payee, cat, class string) {
			if class != "" {
				cat += "/" + class
			}
			add("Rewards Visa", txn{date: d, amount: -amount, payee: payee, cat: cat})
			if !d.After(today) {
				cardTotal += amount
			}
		}
		for w := 0; w < 4; w++ {
			card(day(2+w*7), vary(13500, 30), grocers[r.IntN(len(grocers))], "Groceries", "")
			card(day(5+w*7), vary(3800, 45), restaurants[r.IntN(len(restaurants))], "Dining", "")
		}
		for i := 0; i < 3; i++ {
			card(day(4+i*9), vary(4600, 20), stations[r.IntN(len(stations))], "Auto:Fuel", "")
		}
		card(day(9), vary(7500, 60), shops[r.IntN(len(shops))], "Shopping", "")
		card(day(1), 1599, "Netflix", "Subscriptions", "")
		card(day(6), 1099, "Spotify", "Subscriptions", "")
		if r.IntN(3) == 0 {
			card(day(20), vary(18000, 40), "Tri-Health", "Healthcare:Doctor", "")
		}
		if r.IntN(2) == 0 {
			card(day(24), vary(2400, 30), "CVS Pharmacy", "Healthcare:Pharmacy", "")
		}
		if ms.Month() == time.July {
			card(day(8), 48200, "Delta Air Lines", "Travel", "Vacation")
			card(day(9), 61500, "Beach Resort", "Travel", "Vacation")
			card(day(11), 8900, "Seafood Shack", "Dining", "Vacation")
		}
		if ms.Month() == time.December {
			card(day(10), vary(45000, 20), "Amazon", "Gifts Given", "Christmas")
		}

		// Pay last month's card balance in full.
		transfer("Everyday Checking", "Rewards Visa", day(25), lastCard, "Rewards Visa payment", "")
		lastCard = cardTotal

		// Cash: an ATM withdrawal and a few small purchases.
		transfer("Everyday Checking", "Cash", day(8), 10000, "ATM withdrawal", "")
		add("Cash", txn{date: day(13), amount: -vary(2500, 40), payee: "Farmers Market", cat: "Groceries"})
		add("Cash", txn{date: day(21), amount: -vary(1800, 40), payee: "Coffee Shop", cat: "Dining"})
		add("Cash", txn{date: day(26), amount: -vary(4000, 50), payee: "Haircut", cat: "Personal Care"})

		// Charity by check every quarter (tax deductible).
		if ms.Month()%3 == 0 {
			add("Everyday Checking", txn{date: day(15), amount: -25000, num: fmt.Sprint(check), payee: "Freestore Foodbank", cat: "Charity"})
			check++
		}

		// A work trip paid by card in March and reimbursed in April.
		if ms.Month() == time.March {
			card(day(17), 64230, "Hilton Chicago", "Travel:Work", "")
		}
		if ms.Month() == time.April {
			add("Everyday Checking", txn{date: day(2), amount: 64230, payee: "Acme Widgets", memo: "Expense reimbursement", cat: "Travel:Work"})
		}

		// House value goes up a little each year.
		if ms.Month() == time.January && m > 0 {
			add("House", txn{date: day(1), amount: 900000, payee: "Market value adjustment", cat: "Market Value Change"})
		}

		// Investment records the importer skips (it will handle them later).
		brokerage.txns = append(brokerage.txns, txn{date: day(28), payee: "Buy", memo: "investment"})
	}

	write()
}

// lastCard is the card balance to pay off next month (starting with the
// opening balance).
var lastCard int64 = 112408

func qifDate(d time.Time) string {
	return fmt.Sprintf("%d/%2d'%02d", int(d.Month()), d.Day(), d.Year()%100)
}

func qifAmount(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	whole := fmt.Sprint(c / 100)
	var b strings.Builder
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return fmt.Sprintf("%s%s.%02d", sign, b.String(), c%100)
}

func write() {
	w := os.Stdout
	p := func(s string) { fmt.Fprint(w, s, "\r\n") }

	p("!Option:AutoSwitch")
	p("!Account")
	for _, n := range order {
		a := accts[n]
		p("N" + a.name)
		p("T" + a.qifType)
		p("^")
	}
	p("!Clear:AutoSwitch")

	p("!Type:Cat")
	type cat struct {
		name          string
		income, taxed bool
	}
	for _, c := range []cat{
		{"Salary", true, true}, {"Interest Income", true, true}, {"Bonus", true, true},
		{"Auto", false, false}, {"Auto:Fuel", false, false}, {"Auto:Insurance", false, false}, {"Auto:Loan Interest", false, false},
		{"Charity", false, true}, {"Dining", false, false}, {"Gifts Given", false, false}, {"Groceries", false, false},
		{"Healthcare", false, true}, {"Healthcare:Doctor", false, true}, {"Healthcare:Pharmacy", false, true},
		{"Home", false, false}, {"Home:Insurance", false, false}, {"Market Value Change", true, false},
		{"Personal Care", false, false}, {"Shopping", false, false}, {"Subscriptions", false, false},
		{"Taxes", false, true}, {"Taxes:Federal Income", false, true}, {"Taxes:Medicare", false, true},
		{"Taxes:Property", false, true}, {"Taxes:Social Security", false, true}, {"Taxes:State Income", false, true},
		{"Travel", false, false}, {"Travel:Work", false, false},
		{"Utilities", false, false}, {"Utilities:Electric", false, false}, {"Utilities:Gas", false, false},
		{"Utilities:Internet", false, false}, {"Utilities:Phone", false, false}, {"Utilities:Water", false, false},
	} {
		p("N" + c.name)
		if c.taxed {
			p("T")
		}
		if c.income {
			p("I")
		} else {
			p("E")
		}
		p("^")
	}
	p("!Type:Class")
	for _, c := range []string{"Vacation", "Christmas"} {
		p("N" + c)
		p("^")
	}

	for _, n := range order {
		a := accts[n]
		sort.SliceStable(a.txns, func(i, j int) bool { return a.txns[i].date.Before(a.txns[j].date) })
		p("!Account")
		p("N" + a.name)
		p("T" + a.qifType)
		p("^")
		p("!Type:" + a.qifType)
		for _, t := range a.txns {
			p("D" + qifDate(t.date))
			if a.qifType == "Invst" {
				p("NBuy")
				p("YTotal Market Index Fund")
				p("I100.00")
				p("Q1")
				p("T100.00")
				p("^")
				continue
			}
			p("U" + qifAmount(t.amount))
			p("T" + qifAmount(t.amount))
			if t.cleared != "" {
				p("C" + t.cleared)
			}
			if t.num != "" {
				p("N" + t.num)
			}
			p("P" + t.payee)
			if t.memo != "" {
				p("M" + t.memo)
			}
			if len(t.splits) == 0 {
				p("L" + t.cat)
			}
			for _, s := range t.splits {
				p("S" + s.cat)
				if s.memo != "" {
					p("E" + s.memo)
				}
				p("$" + qifAmount(s.amount))
			}
			p("^")
		}
	}
}
