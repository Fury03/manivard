package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// CartLine is one variant in a cart with what is needed to show and price it.
type CartLine struct {
	VariantID   int64  `db:"variant_id"`
	ProductID   int64  `db:"product_id"`
	SellerID    int64  `db:"seller_id"`
	Title       string `db:"title"`
	Slug        string `db:"slug"`
	VariantName string `db:"variant_name"`
	SellerName  string `db:"seller_name"`
	SellerSlug  string `db:"seller_slug"`
	UnitCents   int64  `db:"unit_cents"`
	Qty         int    `db:"qty"`
	Stock       int    `db:"stock"`
	Listed      bool   `db:"listed"`
	Art         string `db:"art"`
	ArtColor    string `db:"art_color"`
	ImageID     *int64 `db:"image_id"`
}

// Available reports whether the line can be bought as it stands.
func (l CartLine) Available() bool { return l.Listed && l.Stock >= l.Qty }

// LineCents is the unit price times the quantity.
func (l CartLine) LineCents() int64 { return l.UnitCents * int64(l.Qty) }

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

const cartSelect = `select c.variant_id, p.id as product_id, p.seller_id, p.title, p.slug, v.name as variant_name, s.name as seller_name, s.slug as seller_slug,
	coalesce(v.price_cents, p.price_cents) as unit_cents, c.qty, v.stock,
	(p.status = 'published' and s.status = 'approved') as listed, p.art, p.art_color,
	(select i.id from images i where i.product_id = p.id order by i.position, i.id limit 1) as image_id
	from cart_items c join variants v on v.id = c.variant_id join products p on p.id = v.product_id join sellers s on s.id = p.seller_id
	where c.cart = $1 order by s.name, c.added_at`

func cartLines(ctx context.Context, q querier, cart string) ([]CartLine, error) {
	rows, _ := q.Query(ctx, cartSelect, cart)
	return pgx.CollectRows(rows, pgx.RowToStructByName[CartLine])
}

// CartLines returns a cart's lines grouped by seller.
func (s *Store) CartLines(ctx context.Context, cart string) ([]CartLine, error) {
	return cartLines(ctx, s.DB, cart)
}

// CartCount is the number of items in a cart.
func (s *Store) CartCount(ctx context.Context, cart string) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `select coalesce(sum(qty), 0)::int from cart_items where cart = $1`, cart).Scan(&n)
	return n, err
}

// CartAdd adds qty of a variant, never past its stock. ErrOutOfStock if none can be added.
func (s *Store) CartAdd(ctx context.Context, cart string, variantID int64, qty int) error {
	if qty < 1 {
		return ErrConflict
	}
	var stock int
	var listed bool
	err := s.DB.QueryRow(ctx, `select v.stock, (p.status = 'published' and s.status = 'approved') from variants v join products p on p.id = v.product_id
		join sellers s on s.id = p.seller_id where v.id = $1`, variantID).Scan(&stock, &listed)
	if err != nil {
		return notFound(err)
	}
	if !listed || stock < 1 {
		return ErrOutOfStock
	}
	_, err = s.DB.Exec(ctx, `insert into cart_items (cart, variant_id, qty) values ($1,$2,least($3::int,$4::int))
		on conflict (cart, variant_id) do update set qty = least(cart_items.qty + $3::int, $4::int)`, cart, variantID, qty, stock)
	return err
}

// CartSet sets a line's quantity; 0 removes it. A quantity past stock is lowered to stock.
func (s *Store) CartSet(ctx context.Context, cart string, variantID int64, qty int) error {
	if qty <= 0 {
		_, err := s.DB.Exec(ctx, `delete from cart_items where cart = $1 and variant_id = $2`, cart, variantID)
		return err
	}
	_, err := s.DB.Exec(ctx, `update cart_items c set qty = least($3::int, greatest(v.stock, 1)) from variants v where c.cart = $1 and c.variant_id = $2 and v.id = c.variant_id`, cart, variantID, qty)
	return err
}

// CartClear empties a cart.
func (s *Store) CartClear(ctx context.Context, cart string) error {
	_, err := s.DB.Exec(ctx, `delete from cart_items where cart = $1`, cart)
	return err
}
