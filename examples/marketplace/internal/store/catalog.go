package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Categories are fixed: the marketplace sells these kinds of things.
var Categories = []Category{
	{"ceramics", "Ceramics"}, {"kitchen", "Kitchen and dining"}, {"textiles", "Textiles"},
	{"bags", "Bags and leather"}, {"stationery", "Stationery"}, {"home", "Home and candles"},
}

// Category is a slug and its name.
type Category struct{ Slug, Name string }

// CategoryName returns the name for a slug.
func CategoryName(slug string) string {
	for _, c := range Categories {
		if c.Slug == slug {
			return c.Name
		}
	}
	return slug
}

// Product is a listing. Prices are in US cents.
type Product struct {
	ID          int64     `db:"id"`
	SellerID    int64     `db:"seller_id"`
	Slug        string    `db:"slug"`
	Title       string    `db:"title"`
	Description string    `db:"description"`
	Specs       string    `db:"specs"`
	Category    string    `db:"category"`
	PriceCents  int64     `db:"price_cents"`
	Status      string    `db:"status"` // draft, published or hidden (by moderation)
	Art         string    `db:"art"`
	ArtColor    string    `db:"art_color"`
	Seeded      bool      `db:"seeded"`
	Sales       int       `db:"sales"`
	CreatedAt   time.Time `db:"created_at"`
}

const productCols = `id, seller_id, slug, title, description, specs, category, price_cents, status, art, art_color, seeded, sales, created_at`

// Variant is one purchasable option of a product: its own stock and, optionally, price.
type Variant struct {
	ID         int64  `db:"id"`
	ProductID  int64  `db:"product_id"`
	Name       string `db:"name"`
	Stock      int    `db:"stock"`
	PriceCents *int64 `db:"price_cents"`
	Position   int    `db:"position"`
}

// Price returns the variant's price, falling back to the product's.
func (v Variant) Price(p Product) int64 {
	if v.PriceCents != nil {
		return *v.PriceCents
	}
	return p.PriceCents
}

// CreateProduct stores a listing and its variants together.
func (s *Store) CreateProduct(ctx context.Context, p Product, variants []Variant) (Product, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Product{}, err
	}
	defer tx.Rollback(ctx)
	rows, _ := tx.Query(ctx, `insert into products (seller_id, slug, title, description, specs, category, price_cents, status, art, art_color, seeded)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) returning `+productCols,
		p.SellerID, p.Slug, p.Title, p.Description, p.Specs, p.Category, p.PriceCents, orDefault(p.Status, "draft"), p.Art, p.ArtColor, p.Seeded)
	out, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Product])
	if isUnique(err) {
		return Product{}, ErrConflict
	}
	if err != nil {
		return Product{}, err
	}
	for i, v := range variants {
		if _, err := tx.Exec(ctx, `insert into variants (product_id, name, stock, price_cents, position) values ($1,$2,$3,$4,$5)`,
			out.ID, v.Name, v.Stock, v.PriceCents, i); err != nil {
			return Product{}, err
		}
	}
	return out, tx.Commit(ctx)
}

// UpdateProduct changes a listing's text, category and base price.
func (s *Store) UpdateProduct(ctx context.Context, id, sellerID int64, title, desc, specs, category string, price int64) error {
	tag, err := s.DB.Exec(ctx, `update products set title=$3, description=$4, specs=$5, category=$6, price_cents=$7 where id=$1 and seller_id=$2`,
		id, sellerID, title, desc, specs, category, price)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetProductStatus publishes, unpublishes (draft) or hides (moderation) a listing. A seller
// may move between draft and published; only moderation sets or clears hidden.
func (s *Store) SetProductStatus(ctx context.Context, id int64, status string) error {
	_, err := s.DB.Exec(ctx, `update products set status = $2 where id = $1`, id, status)
	return err
}

// Product returns a listing by id.
func (s *Store) Product(ctx context.Context, id int64) (Product, error) {
	rows, _ := s.DB.Query(ctx, `select `+productCols+` from products where id = $1`, id)
	p, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Product])
	return p, notFound(err)
}

// ProductBySlug returns a listing by its address.
func (s *Store) ProductBySlug(ctx context.Context, slug string) (Product, error) {
	rows, _ := s.DB.Query(ctx, `select `+productCols+` from products where slug = $1`, slug)
	p, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Product])
	return p, notFound(err)
}

// Variants returns a product's options in order.
func (s *Store) Variants(ctx context.Context, productID int64) ([]Variant, error) {
	rows, _ := s.DB.Query(ctx, `select id, product_id, name, stock, price_cents, position from variants where product_id = $1 order by position, id`, productID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Variant])
}

// SetVariants replaces a product's options for a seller's edit: existing rows are updated by
// id, new ones (ID 0) added. A variant already sold stays (it is referenced by orders); one
// left out of the list is set to zero stock instead of deleted.
func (s *Store) SetVariants(ctx context.Context, productID, sellerID int64, vs []Variant) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var owner int64
	if err := tx.QueryRow(ctx, `select seller_id from products where id = $1`, productID).Scan(&owner); err != nil {
		return notFound(err)
	}
	if owner != sellerID {
		return ErrForbidden
	}
	keep := map[int64]bool{}
	for i, v := range vs {
		if v.ID != 0 {
			tag, err := tx.Exec(ctx, `update variants set name=$3, stock=$4, price_cents=$5, position=$6 where id=$1 and product_id=$2`, v.ID, productID, v.Name, v.Stock, v.PriceCents, i)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				keep[v.ID] = true
			}
			continue
		}
		var id int64
		if err := tx.QueryRow(ctx, `insert into variants (product_id, name, stock, price_cents, position) values ($1,$2,$3,$4,$5) returning id`,
			productID, v.Name, v.Stock, v.PriceCents, i).Scan(&id); err != nil {
			return err
		}
		keep[id] = true
	}
	rows, _ := tx.Query(ctx, `select id from variants where product_id = $1`, productID)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !keep[id] {
			if _, err := tx.Exec(ctx, `update variants set stock = 0 where id = $1`, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// Filter is a discovery query. Zero values match everything.
type Filter struct {
	Q         string
	Category  string
	SellerID  int64
	MinCents  int64
	MaxCents  int64
	InStock   bool
	Sort      string // newest (default), price_asc, price_desc, popular
	Page      int
	PageSize  int
	AllStatus bool // include drafts and hidden (the seller's and admin's own lists)
}

// Card is a product as a listing grid shows it.
type Card struct {
	Product
	SellerName   string   `db:"seller_name"`
	SellerSlug   string   `db:"seller_slug"`
	SellerVerify bool     `db:"seller_verified"`
	ImageID      *int64   `db:"image_id"`
	InStock      bool     `db:"in_stock"`
	Rating       *float64 `db:"rating"`
	Reviews      int      `db:"reviews"`
}

const cardSelect = `select p.id, p.seller_id, p.slug, p.title, p.description, p.specs, p.category, p.price_cents, p.status, p.art, p.art_color, p.seeded, p.sales, p.created_at,
	s.name as seller_name, s.slug as seller_slug, s.verified as seller_verified,
	(select i.id from images i where i.product_id = p.id order by i.position, i.id limit 1) as image_id,
	exists (select 1 from variants v where v.product_id = p.id and v.stock > 0) as in_stock,
	(select avg(r.rating)::float8 from reviews r where r.product_id = p.id) as rating,
	(select count(*)::int from reviews r where r.product_id = p.id) as reviews
	from products p join sellers s on s.id = p.seller_id`

// Search returns one page of listings and the total that match. Only published listings of
// approved sellers are public; AllStatus lifts that for a seller's or admin's own view.
func (s *Store) Search(ctx context.Context, f Filter) ([]Card, int, error) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if !f.AllStatus {
		where = append(where, `p.status = 'published' and s.status = 'approved'`)
	}
	if f.Q != "" {
		add(`(p.title ilike ? or p.description ilike ? or s.name ilike ? or p.category ilike ?)`, "%"+escapeLike(f.Q)+"%")
	}
	if f.Category != "" {
		add(`p.category = ?`, f.Category)
	}
	if f.SellerID != 0 {
		add(`p.seller_id = ?`, f.SellerID)
	}
	if f.MinCents > 0 {
		add(`p.price_cents >= ?`, f.MinCents)
	}
	if f.MaxCents > 0 {
		add(`p.price_cents <= ?`, f.MaxCents)
	}
	if f.InStock {
		where = append(where, `exists (select 1 from variants v where v.product_id = p.id and v.stock > 0)`)
	}
	cond := ""
	if len(where) > 0 {
		cond = " where " + strings.Join(where, " and ")
	}
	var total int
	if err := s.DB.QueryRow(ctx, `select count(*) from products p join sellers s on s.id = p.seller_id`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := map[string]string{"price_asc": "p.price_cents asc, p.id", "price_desc": "p.price_cents desc, p.id", "popular": "p.sales desc, p.id desc"}[f.Sort]
	if order == "" {
		order = "p.created_at desc, p.id desc"
	}
	size := f.PageSize
	if size < 1 || size > 100 {
		size = 24
	}
	page := max(f.Page, 1)
	rows, _ := s.DB.Query(ctx, cardSelect+cond+" order by "+order+fmt.Sprintf(" limit %d offset %d", size, (page-1)*size), args...)
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByName[Card])
	return cards, total, err
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Card returns one listing in grid form, with its seller.
func (s *Store) Card(ctx context.Context, id int64) (Card, error) {
	rows, _ := s.DB.Query(ctx, cardSelect+` where p.id = $1`, id)
	c, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Card])
	return c, notFound(err)
}

// Image is an uploaded product photo.
type Image struct {
	ID          int64  `db:"id"`
	ProductID   int64  `db:"product_id"`
	ContentType string `db:"content_type"`
	Data        []byte `db:"data"`
	Position    int    `db:"position"`
}

// AddImage stores an uploaded photo for a product the seller owns.
func (s *Store) AddImage(ctx context.Context, productID, sellerID int64, contentType string, data []byte) (int64, error) {
	var id int64
	err := s.DB.QueryRow(ctx, `insert into images (product_id, content_type, data, position)
		select p.id, $3, $4, coalesce((select max(position)+1 from images where product_id = p.id), 0) from products p where p.id = $1 and p.seller_id = $2 returning id`,
		productID, sellerID, contentType, data).Scan(&id)
	return id, notFound(err)
}

// ImageIDs returns the ids of a product's photos in order.
func (s *Store) ImageIDs(ctx context.Context, productID int64) ([]int64, error) {
	rows, _ := s.DB.Query(ctx, `select id from images where product_id = $1 order by position, id`, productID)
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ImageByID returns a photo.
func (s *Store) ImageByID(ctx context.Context, id int64) (Image, error) {
	rows, _ := s.DB.Query(ctx, `select id, product_id, content_type, data, position from images where id = $1`, id)
	im, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Image])
	return im, notFound(err)
}

// DeleteImage removes a photo from a product the seller owns.
func (s *Store) DeleteImage(ctx context.Context, id, sellerID int64) error {
	_, err := s.DB.Exec(ctx, `delete from images i using products p where i.id = $1 and p.id = i.product_id and p.seller_id = $2`, id, sellerID)
	return err
}

// Review is a verified-purchase review.
type Review struct {
	ID        int64     `db:"id"`
	ProductID int64     `db:"product_id"`
	UserID    int64     `db:"user_id"`
	Name      string    `db:"name"`
	Rating    int       `db:"rating"`
	Body      string    `db:"body"`
	CreatedAt time.Time `db:"created_at"`
}

// Reviews lists a product's reviews, newest first.
func (s *Store) Reviews(ctx context.Context, productID int64) ([]Review, error) {
	rows, _ := s.DB.Query(ctx, `select r.id, r.product_id, r.user_id, u.name, r.rating, r.body, r.created_at from reviews r join users u on u.id = r.user_id
		where r.product_id = $1 order by r.created_at desc`, productID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Review])
}

// CanReview reports whether the account has a delivered order of the product and has not reviewed it.
func (s *Store) CanReview(ctx context.Context, userID, productID int64) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists (
		select 1 from order_items oi join seller_orders so on so.id = oi.seller_order_id join orders o on o.id = so.order_id
		where o.user_id = $1 and oi.product_id = $2 and so.status = 'delivered')
		and not exists (select 1 from reviews where user_id = $1 and product_id = $2)`, userID, productID).Scan(&ok)
	return ok, err
}

// AddReview stores a review if CanReview allows it.
func (s *Store) AddReview(ctx context.Context, userID, productID int64, rating int, body string) error {
	ok, err := s.CanReview(ctx, userID, productID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	_, err = s.DB.Exec(ctx, `insert into reviews (product_id, user_id, rating, body) values ($1,$2,$3,$4)`, productID, userID, rating, body)
	return err
}

// Report is a buyer's report of a listing.
type Report struct {
	ID        int64     `db:"id"`
	ProductID int64     `db:"product_id"`
	Title     string    `db:"title"`
	Slug      string    `db:"slug"`
	Reason    string    `db:"reason"`
	Status    string    `db:"status"`
	CreatedAt time.Time `db:"created_at"`
}

// AddReport records a report of a listing; userID 0 is an anonymous report.
func (s *Store) AddReport(ctx context.Context, productID, userID int64, reason string) error {
	var uid *int64
	if userID != 0 {
		uid = &userID
	}
	_, err := s.DB.Exec(ctx, `insert into reports (product_id, user_id, reason) values ($1,$2,$3)`, productID, uid, reason)
	return err
}

// Reports lists reports, open ones first.
func (s *Store) Reports(ctx context.Context) ([]Report, error) {
	rows, _ := s.DB.Query(ctx, `select r.id, r.product_id, p.title, p.slug, r.reason, r.status, r.created_at from reports r join products p on p.id = r.product_id
		order by (r.status = 'open') desc, r.created_at desc limit 200`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Report])
}

// CloseReport marks a report handled.
func (s *Store) CloseReport(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, `update reports set status = 'closed' where id = $1`, id)
	return err
}
