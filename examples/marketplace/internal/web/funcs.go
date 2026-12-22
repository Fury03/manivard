package web

import (
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

var orderWords = map[string]string{
	"pending_payment": "Waiting for payment", "verifying": "Payment being checked", "paid": "Paid", "expired": "Expired",
	"cancelled": "Cancelled", "refunded": "Refunded",
	"processing": "Being prepared", "shipped": "Shipped", "delivered": "Delivered", "refund_pending": "Refund pending",
}

var flagWords = map[string]string{
	"payment_review": "Payment under review", "underpaid": "Part paid", "deposit_returned": "Payment returned",
	"paid_after_expired": "Paid after the window closed", "paid_after_cancelled": "Paid after cancelling",
}

// statusTone picks the visual weight of a status: done, waiting, needs attention, or over.
func statusTone(s string) string {
	switch s {
	case "paid", "delivered", "shipped", "processing":
		return "ok"
	case "refund_pending", "verifying", "payment_review", "underpaid", "paid_after_expired", "paid_after_cancelled", "deposit_returned":
		return "attn"
	case "cancelled", "expired", "refunded":
		return "quiet"
	}
	return "wait"
}

var funcs = template.FuncMap{
	"money":    store.Money,
	"avgCents": func(total int64, n int) string { return store.Money(total / int64(n)) },
	"cat":      store.CategoryName,
	"word":     func(s string) string { return orDefault(orderWords[s], strings.ReplaceAll(s, "_", " ")) },
	"flagWord": func(s string) string { return orDefault(flagWords[s], strings.ReplaceAll(s, "_", " ")) },
	"tone":     statusTone,
	"date":     func(t time.Time) string { return t.Local().Format("2 Jan 2006") },
	"datetime": func(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") },
	"clock":    func(t time.Time) string { return t.UTC().Format("15:04:05") },
	"add":      func(a, b int) int { return a + b },
	"sub":      func(a, b int) int { return a - b },
	"mul":      func(a int64, b int) int64 { return a * int64(b) },
	"seq": func(n int) []int {
		s := make([]int, n)
		for i := range s {
			s[i] = i
		}
		return s
	},
	"hasPrefix": strings.HasPrefix,
	"stars": func(r float64) string {
		n := int(r + 0.5)
		return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
	},
	"avg": func(r *float64) string {
		if r == nil {
			return ""
		}
		return fmt.Sprintf("%.1f", *r)
	},
	"thumb": thumb,
	"artURL": func(kind, color string) string {
		return "/art/" + orDefault(kind, "mug") + "/" + strings.TrimPrefix(orDefault(color, "b5654a"), "#") + ".svg"
	},
	"groups": groups,
	"minus":  func(a, b int64) int64 { return a - b },
	"lower":  strings.ToLower,
	"deliveryName": func(slug string) string {
		if d, ok := store.DeliveryMethodBySlug(slug); ok {
			return d.Name
		}
		return slug
	},
	"fee":      func() int { return store.FeePercent },
	"freeOver": func() string { return store.Money(store.FreeStandardOver) },
	"lines":    func(s string) []string { return strings.Split(strings.TrimSpace(s), "\n") },
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
	"deref": func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	},
	"deref64f": func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	},
	"firstImage": func(ids []int64) *int64 {
		if len(ids) == 0 {
			return nil
		}
		return &ids[0]
	},
	"f64": func(n int) float64 { return float64(n) },
	"derefT": func(t *time.Time) time.Time {
		if t == nil {
			return time.Time{}
		}
		return *t
	},
	"cents": func(c *int64) float64 {
		if c == nil {
			return 0
		}
		return float64(*c) / 100
	},
	"hasOpen": func(ds []store.Dispute) bool {
		for _, d := range ds {
			if d.Status == "open" {
				return true
			}
		}
		return false
	},
	"derefs": func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	},
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// thumb is the picture for a listing: the first uploaded photo, else its drawing.
func thumb(imageID *int64, art, color string) string {
	if imageID != nil {
		return fmt.Sprintf("/img/%d", *imageID)
	}
	return "/art/" + orDefault(art, "mug") + "/" + strings.TrimPrefix(orDefault(color, "b5654a"), "#") + ".svg"
}

// groups spaces an address in groups of eight so it can be read aloud and compared.
func groups(s string) []string {
	var out []string
	for len(s) > 8 {
		out = append(out, s[:8])
		s = s[8:]
	}
	return append(out, s)
}
