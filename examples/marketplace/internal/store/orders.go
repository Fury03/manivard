package store

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Order is one checkout: what the buyer pays in one payment. It is split into one SellerOrder
// per seller, each with its own items, delivery and fulfilment.
type Order struct {
	ID             string     `db:"id"`
	UserID         int64      `db:"user_id"`
	Email          string     `db:"email"`
	ShipName       string     `db:"ship_name"`
	ShipLine1      string     `db:"ship_line1"`
	ShipCity       string     `db:"ship_city"`
	ShipRegion     string     `db:"ship_region"`
	ShipPostcode   string     `db:"ship_postcode"`
	ShipCountry    string     `db:"ship_country"`
	Phone          string     `db:"phone"`
	DeliveryMethod string     `db:"delivery_method"`
	SubtotalCents  int64      `db:"subtotal_cents"`
	DeliveryCents  int64      `db:"delivery_cents"`
	TotalCents     int64      `db:"total_cents"`
	Asset          string     `db:"asset"`
	Amount         string     `db:"amount"`
	Rate           string     `db:"rate"`
	Status         string     `db:"status"`
	Flag           string     `db:"flag"`
	IntentID       *string    `db:"intent_id"`
	PayAddress     string     `db:"pay_address"`
	ExpiresAt      time.Time  `db:"expires_at"`
	PaidAt         *time.Time `db:"paid_at"`
	CreatedAt      time.Time  `db:"created_at"`
}

const orderCols = `id, user_id, email, ship_name, ship_line1, ship_city, ship_region, ship_postcode, ship_country, phone, delivery_method,
	subtotal_cents, delivery_cents, total_cents, asset, amount, rate, status, flag, intent_id, pay_address, expires_at, paid_at, created_at`

// SellerOrder is one seller's part of an order.
type SellerOrder struct {
	ID            int64       `db:"id"`
	OrderID       string      `db:"order_id"`
	SellerID      int64       `db:"seller_id"`
	SellerName    string      `db:"seller_name"`
	SellerSlug    string      `db:"seller_slug"`
	SubtotalCents int64       `db:"subtotal_cents"`
	DeliveryCents int64       `db:"delivery_cents"`
	FeeCents      int64       `db:"fee_cents"`
	Status        string      `db:"status"`
	Tracking      string      `db:"tracking"`
	RefundRef     string      `db:"refund_ref"`
	CreatedAt     time.Time   `db:"created_at"`
	UpdatedAt     time.Time   `db:"updated_at"`
	Items         []OrderItem `db:"-"`
}

// TotalCents is what the buyer pays this seller: items and delivery.
func (so SellerOrder) TotalCents() int64 { return so.SubtotalCents + so.DeliveryCents }

// NetCents is what the seller earns: items less the marketplace fee. Delivery is passed through.
func (so SellerOrder) NetCents() int64 { return so.SubtotalCents - so.FeeCents + so.DeliveryCents }

// OrderItem is a line of a seller order, with the title and price as sold.
type OrderItem struct {
	ID            int64  `db:"id"`
	SellerOrderID int64  `db:"seller_order_id"`
	ProductID     int64  `db:"product_id"`
	VariantID     int64  `db:"variant_id"`
	Title         string `db:"title"`
	VariantName   string `db:"variant_name"`
	UnitCents     int64  `db:"unit_cents"`
	Qty           int    `db:"qty"`
	Slug          string `db:"slug"`
	Art           string `db:"art"`
	ArtColor      string `db:"art_color"`
	ImageID       *int64 `db:"image_id"`
}

// Event is a line of an order's timeline.
type Event struct {
	At   time.Time `db:"at"`
	Text string    `db:"text"`
}

// NewOrderParams is a checkout.
type NewOrderParams struct {
	UserID                                                         int64
	Email, ShipName, Line1, City, Region, Postcode, Country, Phone string
	Delivery                                                       DeliveryMethod
	Cart                                                           string
	Expires                                                        time.Time
	// Quote turns the total in cents into the asset, the amount in its units and the rate used.
	Quote func(totalCents int64) (asset, amount, rate string)
}

// NewOrderID returns "KK-" and five characters that are easy to read out: no 0, 1, I or O.
func NewOrderID() string {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "KK-" + string(b)
}

// CreateOrder turns a cart into an order in one transaction: it re-reads the cart, reserves
// stock (ErrOutOfStock if any line cannot be had), splits the lines into one seller order per
// seller, and empties the cart. The order is pending payment and has no payment intent yet.
func (s *Store) CreateOrder(ctx context.Context, p NewOrderParams) (Order, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return Order{}, err
	}
	defer tx.Rollback(ctx)
	lines, err := cartLines(ctx, tx, p.Cart)
	if err != nil {
		return Order{}, err
	}
	if len(lines) == 0 {
		return Order{}, ErrNotFound
	}
	type group struct {
		sellerID int64
		lines    []CartLine
		subtotal int64
	}
	var groups []*group
	byID := map[int64]*group{}
	for _, l := range lines {
		if !l.Listed {
			return Order{}, ErrOutOfStock
		}
		g := byID[l.SellerID]
		if g == nil {
			g = &group{sellerID: l.SellerID}
			byID[l.SellerID], groups = g, append(groups, g)
		}
		g.lines = append(g.lines, l)
		g.subtotal += l.LineCents()
	}
	var subtotal, delivery int64
	for _, g := range groups {
		subtotal += g.subtotal
		delivery += DeliveryCents(p.Delivery, g.subtotal)
	}
	total := subtotal + delivery
	asset, amount, rate := p.Quote(total)
	id := NewOrderID()
	if _, err := tx.Exec(ctx, `insert into orders (id, user_id, email, ship_name, ship_line1, ship_city, ship_region, ship_postcode, ship_country, phone,
		delivery_method, subtotal_cents, delivery_cents, total_cents, asset, amount, rate, expires_at) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		id, p.UserID, p.Email, p.ShipName, p.Line1, p.City, p.Region, p.Postcode, p.Country, p.Phone, p.Delivery.Slug, subtotal, delivery, total, asset, amount, rate, p.Expires); err != nil {
		return Order{}, err
	}
	for _, g := range groups {
		var soID int64
		if err := tx.QueryRow(ctx, `insert into seller_orders (order_id, seller_id, subtotal_cents, delivery_cents, fee_cents) values ($1,$2,$3,$4,$5) returning id`,
			id, g.sellerID, g.subtotal, DeliveryCents(p.Delivery, g.subtotal), FeeCents(g.subtotal)).Scan(&soID); err != nil {
			return Order{}, err
		}
		for _, l := range g.lines {
			tag, err := tx.Exec(ctx, `update variants set stock = stock - $2 where id = $1 and stock >= $2`, l.VariantID, l.Qty)
			if err != nil {
				return Order{}, err
			}
			if tag.RowsAffected() != 1 {
				return Order{}, ErrOutOfStock
			}
			if _, err := tx.Exec(ctx, `insert into order_items (seller_order_id, product_id, variant_id, title, variant_name, unit_cents, qty) values ($1,$2,$3,$4,$5,$6,$7)`,
				soID, l.ProductID, l.VariantID, l.Title, l.VariantName, l.UnitCents, l.Qty); err != nil {
				return Order{}, err
			}
		}
	}
	if _, err := tx.Exec(ctx, `delete from cart_items where cart = $1`, p.Cart); err != nil {
		return Order{}, err
	}
	if err := addEvent(ctx, tx, id, "Order placed. Waiting for payment."); err != nil {
		return Order{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Order{}, err
	}
	return s.Order(ctx, id)
}

func addEvent(ctx context.Context, tx pgx.Tx, orderID, text string) error {
	_, err := tx.Exec(ctx, `insert into order_events (order_id, text) values ($1,$2)`, orderID, text)
	return err
}

// SetIntent attaches Manivard's payment intent to an order.
func (s *Store) SetIntent(ctx context.Context, orderID, intentID, address string, expires time.Time) error {
	_, err := s.DB.Exec(ctx, `update orders set intent_id = $2, pay_address = $3, expires_at = $4 where id = $1`, orderID, intentID, address, expires)
	if err == nil {
		_, err = s.DB.Exec(ctx, `insert into order_events (order_id, text) values ($1, $2)`, orderID, "Payment instructions created: "+shortAddr(address))
	}
	return err
}

func shortAddr(a string) string {
	if len(a) > 14 {
		return a[:6] + "…" + a[len(a)-6:]
	}
	return a
}

// Order returns one order.
func (s *Store) Order(ctx context.Context, id string) (Order, error) {
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders where id = $1`, id)
	o, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Order])
	return o, notFound(err)
}

// OrderByIntent returns the order a payment intent belongs to.
func (s *Store) OrderByIntent(ctx context.Context, intentID string) (Order, error) {
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders where intent_id = $1`, intentID)
	o, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Order])
	return o, notFound(err)
}

// UserOrders lists an account's orders, newest first.
func (s *Store) UserOrders(ctx context.Context, userID int64) ([]Order, error) {
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders where user_id = $1 order by created_at desc`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Order])
}

const soSelect = `select so.id, so.order_id, so.seller_id, s.name as seller_name, s.slug as seller_slug, so.subtotal_cents, so.delivery_cents, so.fee_cents,
	so.status, so.tracking, so.refund_ref, so.created_at, so.updated_at from seller_orders so join sellers s on s.id = so.seller_id`

func (s *Store) items(ctx context.Context, sos []SellerOrder) error {
	for i := range sos {
		rows, _ := s.DB.Query(ctx, `select oi.id, oi.seller_order_id, oi.product_id, oi.variant_id, oi.title, oi.variant_name, oi.unit_cents, oi.qty, p.slug, p.art, p.art_color,
			(select i.id from images i where i.product_id = p.id order by i.position, i.id limit 1) as image_id
			from order_items oi join products p on p.id = oi.product_id where oi.seller_order_id = $1 order by oi.id`, sos[i].ID)
		its, err := pgx.CollectRows(rows, pgx.RowToStructByName[OrderItem])
		if err != nil {
			return err
		}
		sos[i].Items = its
	}
	return nil
}

// Parts returns an order's seller orders with their items.
func (s *Store) Parts(ctx context.Context, orderID string) ([]SellerOrder, error) {
	rows, _ := s.DB.Query(ctx, soSelect+` where so.order_id = $1 order by s.name`, orderID)
	sos, err := pgx.CollectRows(rows, pgx.RowToStructByName[SellerOrder])
	if err != nil {
		return nil, err
	}
	return sos, s.items(ctx, sos)
}

// OrderEvents returns an order's timeline, oldest first.
func (s *Store) OrderEvents(ctx context.Context, orderID string) ([]Event, error) {
	rows, _ := s.DB.Query(ctx, `select at, text from order_events where order_id = $1 order by at, id`, orderID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Event])
}

// SellerOrderRow is a seller order with the order it belongs to, for a seller's list.
type SellerOrderRow struct {
	SellerOrder
	Order Order
}

// SellerOrders lists a seller's orders, newest first. Orders still waiting for payment are
// left out: the seller has nothing to do for them.
func (s *Store) SellerOrders(ctx context.Context, sellerID int64) ([]SellerOrderRow, error) {
	rows, _ := s.DB.Query(ctx, soSelect+` where so.seller_id = $1 and so.status <> 'pending_payment' order by so.created_at desc limit 200`, sellerID)
	sos, err := pgx.CollectRows(rows, pgx.RowToStructByName[SellerOrder])
	if err != nil {
		return nil, err
	}
	if err := s.items(ctx, sos); err != nil {
		return nil, err
	}
	out := make([]SellerOrderRow, 0, len(sos))
	for _, so := range sos {
		o, err := s.Order(ctx, so.OrderID)
		if err != nil {
			return nil, err
		}
		out = append(out, SellerOrderRow{so, o})
	}
	return out, nil
}

// SellerOrder returns one of a seller's orders.
func (s *Store) SellerOrder(ctx context.Context, id, sellerID int64) (SellerOrderRow, error) {
	rows, _ := s.DB.Query(ctx, soSelect+` where so.id = $1 and so.seller_id = $2`, id, sellerID)
	so, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[SellerOrder])
	if err != nil {
		return SellerOrderRow{}, notFound(err)
	}
	sos := []SellerOrder{so}
	if err := s.items(ctx, sos); err != nil {
		return SellerOrderRow{}, err
	}
	o, err := s.Order(ctx, so.OrderID)
	return SellerOrderRow{sos[0], o}, err
}

// AdminOrders lists orders newest first; attention limits it to those needing a person.
func (s *Store) AdminOrders(ctx context.Context, attention bool) ([]Order, error) {
	cond := ""
	if attention {
		cond = ` where flag <> '' or exists (select 1 from seller_orders so where so.order_id = orders.id and so.status = 'refund_pending')`
	}
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders`+cond+` order by created_at desc limit 200`)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Order])
}

// restock returns the stock of an order's items.
func restock(ctx context.Context, tx pgx.Tx, where string, args ...any) error {
	_, err := tx.Exec(ctx, `update variants v set stock = v.stock + oi.qty from order_items oi join seller_orders so on so.id = oi.seller_order_id
		where oi.variant_id = v.id and `+where, args...)
	return err
}

// ApplyPaymentEvent applies one verified Manivard event to the order its intent belongs to.
// It is idempotent on the event id: a repeat changes nothing and says so. The result is a
// short note for the webhook log. Only a verified event reaches here; no browser request does.
func (s *Store) ApplyPaymentEvent(ctx context.Context, eventID, evType, intentID, match string) (string, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `insert into processed_events (event_id, type, result) values ($1,$2,'') on conflict do nothing`, eventID, evType)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "already applied; ignored", nil
	}
	finish := func(result string) (string, error) {
		if _, err := tx.Exec(ctx, `update processed_events set result = $2 where event_id = $1`, eventID, result); err != nil {
			return "", err
		}
		return result, tx.Commit(ctx)
	}
	rows, _ := tx.Query(ctx, `select `+orderCols+` from orders where intent_id = $1 for update`, intentID)
	o, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Order])
	if err != nil {
		if notFound(err) == ErrNotFound {
			return finish("verified; not about an order")
		}
		return "", err
	}
	note := func(text string) error { return addEvent(ctx, tx, o.ID, text) }
	open := o.Status == "pending_payment" || o.Status == "verifying"
	result := "verified; applied to order " + o.ID
	switch evType {
	case "payment_intent.paid":
		switch {
		case open:
			err = s.markPaid(ctx, tx, o, "Payment received and verified by Manivard.")
		case o.Status == "expired" || o.Status == "cancelled":
			// Money arrived for an order the marketplace had given up on: keep it paid, say why it
			// needs a person, and let the admin decide (ship it, or refund).
			flag := "paid_after_" + o.Status
			if _, err = tx.Exec(ctx, `update orders set status = 'paid', flag = $2, paid_at = now() where id = $1`, o.ID, flag); err == nil {
				_, err = tx.Exec(ctx, `update seller_orders set status = case when status = 'cancelled' then 'refund_pending' else status end where order_id = $1`, o.ID)
			}
			if err == nil {
				err = note("Payment arrived after the order was " + o.Status + ". It needs a person: ship it or refund it.")
			}
			result = "applied; payment after " + o.Status + ", flagged"
		default:
			result = "applied; order already " + o.Status
		}
	case "deposit.detected", "deposit.attributed", "deposit.verification_started":
		if o.Status == "pending_payment" {
			if _, err = tx.Exec(ctx, `update orders set status = 'verifying' where id = $1`, o.ID); err == nil {
				err = note("A payment was seen on the network. It is being checked before it counts.")
			}
		}
	case "deposit.held", "deposit.quarantined":
		if open {
			word := strings.TrimPrefix(evType, "deposit.")
			if _, err = tx.Exec(ctx, `update orders set status = 'verifying', flag = 'payment_review' where id = $1`, o.ID); err == nil {
				err = note("A payment was " + word + " by the payment checks and is not credited. Do not send it again; it will be returned to the sender.")
			}
		}
	case "deposit.credited":
		if open && match == "under" {
			if _, err = tx.Exec(ctx, `update orders set status = 'verifying', flag = 'underpaid' where id = $1`, o.ID); err == nil {
				err = note("A payment was credited but it is less than the order total. Send the rest to the same address.")
			}
		} else if open {
			err = note("A payment was credited (" + orDash(match) + ").")
		}
	case "deposit.refunded":
		if open {
			if _, err = tx.Exec(ctx, `update orders set status = 'pending_payment', flag = 'deposit_returned' where id = $1`, o.ID); err == nil {
				err = note("A payment that was held for review was returned to its sender. The order is still waiting for payment.")
			}
		}
	case "payment_intent.expired":
		if open {
			err = s.expire(ctx, tx, o)
		}
	default:
		result = "verified; recorded, no change to the order"
	}
	if err != nil {
		return "", err
	}
	return finish(result)
}

func orDash(s string) string {
	if s == "" {
		return "exact"
	}
	return s
}

func (s *Store) markPaid(ctx context.Context, tx pgx.Tx, o Order, text string) error {
	if _, err := tx.Exec(ctx, `update orders set status = 'paid', flag = '', paid_at = now() where id = $1`, o.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update seller_orders set status = 'paid', updated_at = now() where order_id = $1 and status = 'pending_payment'`, o.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update products p set sales = p.sales + oi.qty from order_items oi join seller_orders so on so.id = oi.seller_order_id
		where oi.product_id = p.id and so.order_id = $1`, o.ID); err != nil {
		return err
	}
	return addEvent(ctx, tx, o.ID, text)
}

func (s *Store) expire(ctx context.Context, tx pgx.Tx, o Order) error {
	if _, err := tx.Exec(ctx, `update orders set status = 'expired', flag = '' where id = $1`, o.ID); err != nil {
		return err
	}
	if err := restock(ctx, tx, `so.order_id = $1`, o.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update seller_orders set status = 'cancelled', updated_at = now() where order_id = $1`, o.ID); err != nil {
		return err
	}
	return addEvent(ctx, tx, o.ID, "The payment window closed with no payment. The items were released.")
}

// MarkPaidVerified marks an order paid because Manivard itself, asked server to server, says
// its payment intent is paid. It is the reconciler's path when a webhook was lost.
func (s *Store) MarkPaidVerified(ctx context.Context, orderID string) (bool, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	rows, _ := tx.Query(ctx, `select `+orderCols+` from orders where id = $1 for update`, orderID)
	o, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Order])
	if err != nil {
		return false, notFound(err)
	}
	if o.Status != "pending_payment" && o.Status != "verifying" {
		return false, nil
	}
	if err := s.markPaid(ctx, tx, o, "Payment confirmed by asking Manivard directly (no webhook had arrived)."); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// ExpireDue expires orders still waiting for payment past their deadline and returns how many.
// An order whose payment is under review is left to Manivard's own expiry event.
func (s *Store) ExpireDue(ctx context.Context, at time.Time) (int, error) {
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders where status = 'pending_payment' and expires_at < $1 and flag <> 'payment_review'`, at)
	due, err := pgx.CollectRows(rows, pgx.RowToStructByName[Order])
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range due {
		tx, err := s.DB.Begin(ctx)
		if err != nil {
			return n, err
		}
		var st string
		if err := tx.QueryRow(ctx, `select status from orders where id = $1 for update`, o.ID).Scan(&st); err != nil || st != "pending_payment" {
			tx.Rollback(ctx)
			continue
		}
		if err := s.expire(ctx, tx, o); err != nil {
			tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// UnpaidOlderThan lists orders with a payment intent still waiting, created before cutoff:
// the ones the reconciler asks Manivard about.
func (s *Store) UnpaidOlderThan(ctx context.Context, cutoff time.Time) ([]Order, error) {
	rows, _ := s.DB.Query(ctx, `select `+orderCols+` from orders where status in ('pending_payment','verifying') and intent_id is not null and created_at < $1 order by created_at limit 100`, cutoff)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Order])
}

// Abandon cancels an order the marketplace could not finish placing (for instance Manivard
// could not make its payment intent): the items are released and the reason is on its timeline.
func (s *Store) Abandon(ctx context.Context, orderID, reason string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `update orders set status = 'cancelled' where id = $1 and status = 'pending_payment'`, orderID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := restock(ctx, tx, `so.order_id = $1`, orderID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update seller_orders set status = 'cancelled', updated_at = now() where order_id = $1`, orderID); err != nil {
		return err
	}
	if err := addEvent(ctx, tx, orderID, reason); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Cancel is a buyer cancelling their own order. Before payment it is cancelled and the items
// released. After payment, each seller order not yet shipped goes to refund pending and its
// items are released; a shipped one cannot be cancelled. ErrForbidden if nothing can be cancelled.
func (s *Store) Cancel(ctx context.Context, orderID string, userID int64) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, _ := tx.Query(ctx, `select `+orderCols+` from orders where id = $1 for update`, orderID)
	o, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Order])
	if err != nil {
		return notFound(err)
	}
	if o.UserID != userID {
		return ErrNotFound
	}
	switch o.Status {
	case "pending_payment", "verifying":
		if _, err := tx.Exec(ctx, `update orders set status = 'cancelled' where id = $1`, o.ID); err != nil {
			return err
		}
		if err := restock(ctx, tx, `so.order_id = $1`, o.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update seller_orders set status = 'cancelled', updated_at = now() where order_id = $1`, o.ID); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, o.ID, "You cancelled the order before paying. If you already sent a payment, it will be flagged for the marketplace to refund."); err != nil {
			return err
		}
	case "paid":
		if err := restock(ctx, tx, `so.order_id = $1 and so.status in ('paid','processing')`, o.ID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `update seller_orders set status = 'refund_pending', updated_at = now() where order_id = $1 and status in ('paid','processing')`, o.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrForbidden
		}
		if err := addEvent(ctx, tx, o.ID, "You asked to cancel. A refund is pending for the parts that had not shipped."); err != nil {
			return err
		}
	default:
		return ErrForbidden
	}
	return tx.Commit(ctx)
}

var fulfilmentNext = map[string][]string{
	"paid":       {"processing", "cancelled"},
	"processing": {"shipped", "cancelled"},
	"shipped":    {"delivered"},
}

// SetFulfilment moves one of a seller's orders forward: paid to processing to shipped to
// delivered. Cancelling an order not yet shipped sends it to refund pending and releases its
// items. Any other move is ErrForbidden.
func (s *Store) SetFulfilment(ctx context.Context, soID, sellerID int64, to, tracking string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var cur, orderID, seller string
	if err := tx.QueryRow(ctx, `select so.status, so.order_id, s.name from seller_orders so join sellers s on s.id = so.seller_id where so.id = $1 and so.seller_id = $2 for update of so`, soID, sellerID).Scan(&cur, &orderID, &seller); err != nil {
		return notFound(err)
	}
	ok := false
	for _, n := range fulfilmentNext[cur] {
		ok = ok || n == to
	}
	if !ok {
		return ErrForbidden
	}
	stored, text := to, ""
	switch to {
	case "processing":
		text = seller + " is preparing your items."
	case "shipped":
		text = seller + " shipped your items."
		if tracking != "" {
			text += " Tracking: " + tracking + "."
		}
	case "delivered":
		text = seller + "'s items were delivered."
	case "cancelled":
		stored = "refund_pending"
		text = seller + " cancelled its part of the order. A refund is pending."
		if err := restock(ctx, tx, `so.id = $1`, soID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `update seller_orders set status = $2, tracking = case when $3 <> '' then $3 else tracking end, updated_at = now() where id = $1`, soID, stored, tracking); err != nil {
		return err
	}
	if err := addEvent(ctx, tx, orderID, text); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MarkRefunded records that the marketplace sent a refund for a seller order (ref is the
// payment reference). When every part of an order is refunded or cancelled, the order is refunded.
func (s *Store) MarkRefunded(ctx context.Context, soID int64, ref string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var orderID, seller string
	err = tx.QueryRow(ctx, `update seller_orders so set status = 'refunded', refund_ref = $2, updated_at = now() from sellers s
		where so.id = $1 and so.status = 'refund_pending' and s.id = so.seller_id returning so.order_id, s.name`, soID, ref).Scan(&orderID, &seller)
	if err != nil {
		if notFound(err) == ErrNotFound {
			return ErrForbidden
		}
		return err
	}
	if err := addEvent(ctx, tx, orderID, "Refund sent for "+seller+"'s part. Reference: "+ref+"."); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update orders set status = 'refunded', flag = '' where id = $1
		and not exists (select 1 from seller_orders where order_id = $1 and status not in ('refunded','cancelled'))`, orderID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ClearFlag marks an order's exception as handled.
func (s *Store) ClearFlag(ctx context.Context, orderID string) error {
	_, err := s.DB.Exec(ctx, `update orders set flag = '' where id = $1`, orderID)
	return err
}

// SellerStats is a seller's dashboard.
type SellerStats struct {
	Orders, ToFulfil, Listed, LowStock, RefundPending int
	// Cents, by what has happened to the money.
	Sales, Fees, PendingSettlement, ReadyToSettle, Refunded int64
}

// SellerStats totals a seller's orders and listings.
func (s *Store) SellerStats(ctx context.Context, sellerID int64) (SellerStats, error) {
	var st SellerStats
	err := s.DB.QueryRow(ctx, `select
		(select count(*) from seller_orders where seller_id = $1 and status not in ('pending_payment','cancelled')),
		(select count(*) from seller_orders where seller_id = $1 and status in ('paid','processing')),
		(select count(*) from products where seller_id = $1 and status = 'published'),
		(select count(*) from variants v join products p on p.id = v.product_id where p.seller_id = $1 and p.status = 'published' and v.stock <= 3),
		(select count(*) from seller_orders where seller_id = $1 and status = 'refund_pending'),
		coalesce((select sum(subtotal_cents) from seller_orders where seller_id = $1 and status in ('paid','processing','shipped','delivered')), 0),
		coalesce((select sum(fee_cents) from seller_orders where seller_id = $1 and status in ('paid','processing','shipped','delivered')), 0),
		coalesce((select sum(subtotal_cents - fee_cents + delivery_cents) from seller_orders where seller_id = $1 and status in ('paid','processing','shipped')), 0),
		coalesce((select sum(subtotal_cents - fee_cents + delivery_cents) from seller_orders where seller_id = $1 and status = 'delivered'), 0),
		coalesce((select sum(subtotal_cents + delivery_cents) from seller_orders where seller_id = $1 and status = 'refunded'), 0)`, sellerID).Scan(
		&st.Orders, &st.ToFulfil, &st.Listed, &st.LowStock, &st.RefundPending, &st.Sales, &st.Fees, &st.PendingSettlement, &st.ReadyToSettle, &st.Refunded)
	return st, err
}

// AdminStats is the marketplace overview.
type AdminStats struct {
	Users, Sellers, PendingSellers, Products, Hidden, Orders, Paid, Attention, OpenReports, OpenDisputes int
	GrossCents                                                                                           int64
}

// AdminStats totals the marketplace.
func (s *Store) AdminStats(ctx context.Context) (AdminStats, error) {
	var st AdminStats
	err := s.DB.QueryRow(ctx, `select
		(select count(*) from users), (select count(*) from sellers where status = 'approved'), (select count(*) from sellers where status = 'pending'),
		(select count(*) from products where status = 'published'), (select count(*) from products where status = 'hidden'),
		(select count(*) from orders), (select count(*) from orders where status = 'paid'),
		(select count(*) from orders where flag <> '' or exists (select 1 from seller_orders so where so.order_id = orders.id and so.status = 'refund_pending')),
		(select count(*) from reports where status = 'open'), (select count(*) from disputes where status = 'open'),
		coalesce((select sum(total_cents) from orders where status = 'paid'), 0)`).Scan(
		&st.Users, &st.Sellers, &st.PendingSellers, &st.Products, &st.Hidden, &st.Orders, &st.Paid, &st.Attention, &st.OpenReports, &st.OpenDisputes, &st.GrossCents)
	return st, err
}
