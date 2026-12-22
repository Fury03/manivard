package web

import (
	"testing"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

func TestSalesBarsScaleToTheTallestDay(t *testing.T) {
	d0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	bars := salesBars([]store.DayTotal{{Day: d0, Cents: 0}, {Day: d0.AddDate(0, 0, 1), Cents: 100}, {Day: d0.AddDate(0, 0, 2), Cents: 1}, {Day: d0.AddDate(0, 0, 3), Cents: 400, Orders: 2}})
	if bars[0].H != 0 {
		t.Errorf("an empty day should have no bar: %+v", bars[0])
	}
	if bars[3].H != chartH || bars[3].Y != 0 {
		t.Errorf("the tallest day fills the chart: %+v", bars[3])
	}
	if bars[1].H != chartH/4 {
		t.Errorf("a quarter of the tallest: %+v", bars[1])
	}
	if bars[2].H < 2 {
		t.Errorf("a day with a sale always shows: %+v", bars[2])
	}
	if bars[3].X+bars[3].W > chartW {
		t.Errorf("bars stay inside the chart: %+v", bars[3])
	}
	if got := salesBars(nil); len(got) != 0 {
		t.Errorf("no days, no bars: %v", got)
	}
}
