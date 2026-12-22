package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// DayTotal is one day of a seller's sales: parcels that reached payment and their item value.
type DayTotal struct {
	Day    time.Time `db:"day"`
	Orders int       `db:"orders"`
	Cents  int64     `db:"cents"`
}

// ProductTotal is one product's units and item value over a period.
type ProductTotal struct {
	Title string `db:"title"`
	Slug  string `db:"slug"`
	Units int    `db:"units"`
	Cents int64  `db:"cents"`
}

// soldStatuses are the parcel states that count as a sale: paid and beyond, not cancelled or refunded.
const soldStatuses = `('paid','processing','shipped','delivered')`

// SellerDays returns one row per day for the last n days (oldest first), zero where nothing sold.
func (s *Store) SellerDays(ctx context.Context, sellerID int64, n int) ([]DayTotal, error) {
	rows, _ := s.DB.Query(ctx, `select d::date as day, count(so.id)::int as orders, coalesce(sum(so.subtotal_cents), 0)::bigint as cents
		from generate_series(current_date - ($2::int - 1), current_date, interval '1 day') d
		left join seller_orders so on so.seller_id = $1 and so.created_at::date = d::date and so.status in `+soldStatuses+`
		group by d order by d`, sellerID, n)
	return pgx.CollectRows(rows, pgx.RowToStructByName[DayTotal])
}

// SellerTop returns the seller's best products over the last n days by item value.
func (s *Store) SellerTop(ctx context.Context, sellerID int64, n, limit int) ([]ProductTotal, error) {
	rows, _ := s.DB.Query(ctx, `select p.title, p.slug, sum(oi.qty)::int as units, sum(oi.qty * oi.unit_cents)::bigint as cents
		from order_items oi join seller_orders so on so.id = oi.seller_order_id join products p on p.id = oi.product_id
		where so.seller_id = $1 and so.status in `+soldStatuses+` and so.created_at >= current_date - ($2::int - 1)
		group by p.id order by cents desc, p.title limit $3`, sellerID, n, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[ProductTotal])
}
