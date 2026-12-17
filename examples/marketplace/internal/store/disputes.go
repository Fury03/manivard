package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Dispute is a thread about one seller's part of an order.
type Dispute struct {
	ID            int64      `db:"id"`
	SellerOrderID int64      `db:"seller_order_id"`
	OrderID       string     `db:"order_id"`
	BuyerID       int64      `db:"buyer_id"`
	BuyerName     string     `db:"buyer_name"`
	SellerID      int64      `db:"seller_id"`
	SellerName    string     `db:"seller_name"`
	SellerUserID  int64      `db:"seller_user_id"`
	Status        string     `db:"status"`
	Outcome       string     `db:"outcome"`
	CreatedAt     time.Time  `db:"created_at"`
	ResolvedAt    *time.Time `db:"resolved_at"`
}

// DisputeMessage is one line of a thread.
type DisputeMessage struct {
	ID     int64     `db:"id"`
	UserID int64     `db:"user_id"`
	Name   string    `db:"name"`
	Role   string    `db:"role"`
	Body   string    `db:"body"`
	At     time.Time `db:"at"`
}

const disputeSelect = `select d.id, d.seller_order_id, d.order_id, d.buyer_id, b.name as buyer_name, d.seller_id, s.name as seller_name, s.user_id as seller_user_id,
	d.status, d.outcome, d.created_at, d.resolved_at
	from disputes d join users b on b.id = d.buyer_id join sellers s on s.id = d.seller_id`

// Dispute returns one thread.
func (s *Store) Dispute(ctx context.Context, id int64) (Dispute, error) {
	rows, _ := s.DB.Query(ctx, disputeSelect+` where d.id = $1`, id)
	d, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Dispute])
	return d, notFound(err)
}

// DisputesOfOrder lists the threads on an order, newest first.
func (s *Store) DisputesOfOrder(ctx context.Context, orderID string) ([]Dispute, error) {
	rows, _ := s.DB.Query(ctx, disputeSelect+` where d.order_id = $1 order by d.created_at desc`, orderID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Dispute])
}

// DisputesOfSeller lists the threads about a seller's orders, open ones first.
func (s *Store) DisputesOfSeller(ctx context.Context, sellerID int64) ([]Dispute, error) {
	rows, _ := s.DB.Query(ctx, disputeSelect+` where d.seller_id = $1 order by (d.status = 'open') desc, d.created_at desc`, sellerID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Dispute])
}

// DisputesOfSellerOrder lists the threads on one seller's part of an order.
func (s *Store) DisputesOfSellerOrder(ctx context.Context, soID int64) ([]Dispute, error) {
	rows, _ := s.DB.Query(ctx, disputeSelect+` where d.seller_order_id = $1 order by d.created_at desc`, soID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Dispute])
}

// AllDisputes lists every thread for the admin, open ones first.
func (s *Store) AllDisputes(ctx context.Context) ([]Dispute, error) {
	rows, _ := s.DB.Query(ctx, disputeSelect+` order by (d.status = 'open') desc, d.created_at desc limit 200`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Dispute])
}

// DisputeMessages returns a thread's lines in order.
func (s *Store) DisputeMessages(ctx context.Context, id int64) ([]DisputeMessage, error) {
	rows, _ := s.DB.Query(ctx, `select m.id, m.user_id, u.name, m.role, m.body, m.at from dispute_messages m join users u on u.id = m.user_id
		where m.dispute_id = $1 order by m.at, m.id`, id)
	return pgx.CollectRows(rows, pgx.RowToStructByName[DisputeMessage])
}

// OpenDispute starts a thread for the buyer about one seller's part of their order. A part that is
// not paid yet, or was cancelled or refunded, cannot be disputed, and a part has one open thread.
func (s *Store) OpenDispute(ctx context.Context, buyerID int64, orderID string, soID int64, body string) (int64, error) {
	body = strings.TrimSpace(body)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var sellerID int64
	var status string
	err = tx.QueryRow(ctx, `select so.seller_id, so.status from seller_orders so join orders o on o.id = so.order_id
		where so.id = $1 and so.order_id = $2 and o.user_id = $3`, soID, orderID, buyerID).Scan(&sellerID, &status)
	if err != nil {
		return 0, notFound(err)
	}
	switch status {
	case "paid", "processing", "shipped", "delivered":
	default:
		return 0, ErrForbidden
	}
	var id int64
	err = tx.QueryRow(ctx, `insert into disputes (seller_order_id, order_id, buyer_id, seller_id) values ($1,$2,$3,$4) returning id`, soID, orderID, buyerID, sellerID).Scan(&id)
	if isUnique(err) {
		return 0, ErrConflict
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `insert into dispute_messages (dispute_id, user_id, role, body) values ($1,$2,'buyer',$3)`, id, buyerID, body); err != nil {
		return 0, err
	}
	if err = addEvent(ctx, tx, orderID, "A dispute was opened about this order."); err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// AddDisputeMessage appends a line to an open thread.
func (s *Store) AddDisputeMessage(ctx context.Context, disputeID, userID int64, role, body string) error {
	tag, err := s.DB.Exec(ctx, `insert into dispute_messages (dispute_id, user_id, role, body)
		select id, $2, $3, $4 from disputes where id = $1 and status = 'open'`, disputeID, userID, role, strings.TrimSpace(body))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

// ResolveDispute closes a thread with the admin's outcome.
func (s *Store) ResolveDispute(ctx context.Context, id, adminID int64, outcome string) error {
	outcome = strings.TrimSpace(outcome)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var orderID string
	err = tx.QueryRow(ctx, `update disputes set status = 'resolved', outcome = $2, resolved_at = now() where id = $1 and status = 'open' returning order_id`, id, outcome).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `insert into dispute_messages (dispute_id, user_id, role, body) values ($1,$2,'admin',$3)`, id, adminID, "Resolved: "+outcome); err != nil {
		return err
	}
	if err = addEvent(ctx, tx, orderID, "The dispute was resolved."); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Rating is an average of review ratings and how many there are.
type Rating struct {
	Avg   float64
	Count int
}

// SellerRatings returns each seller's average rating over the verified-purchase reviews of its
// products. A seller with no reviews has no entry: there is no invented rating.
func (s *Store) SellerRatings(ctx context.Context) (map[int64]Rating, error) {
	rows, err := s.DB.Query(ctx, `select p.seller_id, avg(r.rating)::float8, count(*)::int from reviews r join products p on p.id = r.product_id group by p.seller_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Rating{}
	for rows.Next() {
		var id int64
		var r Rating
		if err := rows.Scan(&id, &r.Avg, &r.Count); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}
