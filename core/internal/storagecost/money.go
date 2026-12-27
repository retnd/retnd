package storagecost

import (
	"math/big"
	"strings"
)

type Amount struct {
	Micro int64 `json:"micro"`
	Cents int64 `json:"cents"`
}

type Line struct {
	Item   string  `json:"item"`
	Amount *Amount `json:"amount"`
	Reason string  `json:"reason,omitempty"`
}

type Rate struct {
	Item    string  `json:"item"`
	Per     string  `json:"per"`
	Decimal *string `json:"decimal"`
	AtLeast *string `json:"at_least,omitempty"`
	Reason  string  `json:"reason,omitempty"`
}

type Total struct {
	Amount  *Amount `json:"amount"`
	AtLeast *Amount `json:"at_least,omitempty"`
	Reason  string  `json:"reason,omitempty"`
}

type Row struct {
	ID         string      `json:"id"`
	Label      string      `json:"label"`
	Kind       string      `json:"kind"`
	Currency   string      `json:"currency"`
	Copies     *int        `json:"copies"`
	Places     *int        `json:"places"`
	Redundancy *Redundancy `json:"redundancy"`
	LimitedBy  string      `json:"limited_by,omitempty"`
	MinDays    *int        `json:"minimum_storage_days"`
	EarlyFee   bool        `json:"early_delete_charged"`
	PricesFrom string      `json:"prices_from,omitempty"`
	Source     string      `json:"source,omitempty"`
	Rates      []Rate      `json:"rates"`
	Lines      []Line      `json:"lines"`
	Month      Total       `json:"month"`
	Restore    Total       `json:"restore"`
	Caveats    []string    `json:"caveats,omitempty"`
	Converted  *Amount     `json:"converted,omitempty"`
}

const (
	bytesPerGB  = 1_000_000_000
	bytesPerGiB = 1 << 30
	daysInMonth = 30
)

var hoursInMonth = big.NewRat(7305, 10)

func rat(n int64) *big.Rat { return new(big.Rat).SetInt64(n) }

func ratio(n, d int64) *big.Rat { return big.NewRat(n, d) }

func mul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }

func add(a, b *big.Rat) *big.Rat { return new(big.Rat).Add(a, b) }

func sub(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }

func quo(a, b *big.Rat) *big.Rat { return new(big.Rat).Quo(a, b) }

func minRat(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) <= 0 {
		return a
	}
	return b
}

func scaled(r *big.Rat, scale int64) int64 {
	n := mul(r, rat(scale))
	twice := new(big.Int).Mul(n.Num(), big.NewInt(2))
	twice.Add(twice, n.Denom())
	denom := new(big.Int).Mul(n.Denom(), big.NewInt(2))
	return new(big.Int).Div(twice, denom).Int64()
}

func amount(r *big.Rat) *Amount {
	return &Amount{Micro: scaled(r, 1_000_000), Cents: scaled(r, 100)}
}

func decimal(r *big.Rat) *string {
	s := r.FloatString(9)
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		s = "0"
	}
	return &s
}

type ledger struct {
	lines   []Line
	sum     *big.Rat
	unknown []string
	caveats []string
}

func newLedger() *ledger { return &ledger{sum: new(big.Rat), lines: []Line{}} }

func (l *ledger) add(item string, v *big.Rat) {
	l.sum = add(l.sum, v)
	l.lines = append(l.lines, Line{Item: item, Amount: amount(v)})
}

func (l *ledger) missing(item, reason string) {
	l.unknown = append(l.unknown, item+": "+reason)
	l.lines = append(l.lines, Line{Item: item, Reason: reason})
}

func (l *ledger) note(s string) { l.caveats = append(l.caveats, s) }

func (l *ledger) total() Total {
	if len(l.unknown) == 0 {
		return Total{Amount: amount(l.sum)}
	}
	return Total{AtLeast: amount(l.sum), Reason: strings.Join(l.unknown, "; ")}
}
