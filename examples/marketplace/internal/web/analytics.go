package web

import (
	"net/http"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// bar is one column of the sales chart, in SVG units.
type bar struct {
	X, Y, W, H int
	Label      string
	Cents      int64
	Orders     int
}

const (
	chartW = 720
	chartH = 160
)

// salesBars scales the days to the chart; the tallest day fills it.
func salesBars(days []store.DayTotal) []bar {
	var max int64
	for _, d := range days {
		if d.Cents > max {
			max = d.Cents
		}
	}
	slot := chartW / max1(len(days))
	out := make([]bar, 0, len(days))
	for i, d := range days {
		h := 0
		if max > 0 {
			h = int(d.Cents * int64(chartH) / max)
		}
		if d.Cents > 0 && h < 2 {
			h = 2
		}
		out = append(out, bar{X: i * slot, Y: chartH - h, W: slot - 2, H: h, Label: d.Day.Format("2 Jan"), Cents: d.Cents, Orders: d.Orders})
	}
	return out
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func (s *Server) sellerAnalytics(w http.ResponseWriter, r *http.Request, u *store.User) {
	sl, ok := s.mine(w, r, u)
	if !ok {
		return
	}
	days := 30
	ctx := r.Context()
	series, err := s.Store.SellerDays(ctx, sl.ID, days)
	if err != nil {
		s.fail(w, r, "load your sales", err)
		return
	}
	top, _ := s.Store.SellerTop(ctx, sl.ID, days, 8)
	var total int64
	var orders int
	for _, d := range series {
		total += d.Cents
		orders += d.Orders
	}
	s.render(w, r, "seller_analytics", http.StatusOK, map[string]any{"Title": "Sales", "S": sl, "Bars": salesBars(series), "Days": days, "Total": total, "Orders": orders,
		"Top": top, "ChartW": chartW, "ChartH": chartH, "First": series[0].Day, "Last": series[len(series)-1].Day})
}
