package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Notification is something that happened to a buyer: an update on one of their orders, a seller's answer to
// their question, or a new message in one of their disputes. It is read from the records themselves, not stored.
type Notification struct {
	At   time.Time `db:"at"`
	Kind string    `db:"kind"`
	Text string    `db:"text"`
	Link string    `db:"link"`
}

// BuyerNotifications returns the user's 50 most recent notifications, newest first.
func (s *Store) BuyerNotifications(ctx context.Context, userID int64) ([]Notification, error) {
	rows, _ := s.DB.Query(ctx, `
		select * from (
			select e.at, 'order' as kind, 'Order ' || o.id || ': ' || e.text as text, '/account/orders/' || o.id as link
			  from order_events e join orders o on o.id = e.order_id where o.user_id = $1
			union all
			select q.answered_at, 'answer', p.title || ': ' || s.name || ' answered your question.', '/account/enquiries'
			  from enquiries q join products p on p.id = q.product_id join sellers s on s.id = q.seller_id
			  where q.buyer_id = $1 and q.answered_at is not null
			union all
			select m.at, 'dispute', 'New message in your dispute on order ' || d.order_id || ' from the ' || m.role || '.', '/disputes/' || d.id
			  from dispute_messages m join disputes d on d.id = m.dispute_id where d.buyer_id = $1 and m.user_id <> $1
		) n order by at desc limit 50`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Notification])
}
