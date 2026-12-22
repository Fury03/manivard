package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Enquiry is a buyer's question to a seller about one product, and the seller's answer once given.
type Enquiry struct {
	ID          int64      `db:"id"`
	ProductID   int64      `db:"product_id"`
	ProductSlug string     `db:"product_slug"`
	ProductName string     `db:"product_title"`
	SellerID    int64      `db:"seller_id"`
	SellerName  string     `db:"seller_name"`
	BuyerID     int64      `db:"buyer_id"`
	BuyerName   string     `db:"buyer_name"`
	Question    string     `db:"question"`
	Answer      string     `db:"answer"`
	CreatedAt   time.Time  `db:"created_at"`
	AnsweredAt  *time.Time `db:"answered_at"`
}

const enquirySelect = `select e.id, e.product_id, p.slug as product_slug, p.title as product_title, e.seller_id, s.name as seller_name,
	e.buyer_id, u.name as buyer_name, e.question, e.answer, e.created_at, e.answered_at
	from enquiries e join products p on p.id = e.product_id join sellers s on s.id = e.seller_id join users u on u.id = e.buyer_id`

// AskSeller records a question about a product. The text is trimmed and must be 1 to 1000 characters.
func (s *Store) AskSeller(ctx context.Context, buyerID, productID int64, question string) error {
	question = strings.TrimSpace(question)
	if question == "" || len(question) > 1000 {
		return ErrInvalid
	}
	tag, err := s.DB.Exec(ctx, `insert into enquiries (product_id, seller_id, buyer_id, question)
		select p.id, p.seller_id, $1, $3 from products p where p.id = $2`, buyerID, productID, question)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AnswerEnquiry stores the seller's answer. Only the product's seller can answer, and only once.
func (s *Store) AnswerEnquiry(ctx context.Context, sellerID, id int64, answer string) error {
	answer = strings.TrimSpace(answer)
	if answer == "" || len(answer) > 2000 {
		return ErrInvalid
	}
	tag, err := s.DB.Exec(ctx, `update enquiries set answer = $3, answered_at = now() where id = $2 and seller_id = $1 and answered_at is null`, sellerID, id, answer)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SellerEnquiries lists a seller's enquiries, unanswered first, then newest first.
func (s *Store) SellerEnquiries(ctx context.Context, sellerID int64) ([]Enquiry, error) {
	rows, _ := s.DB.Query(ctx, enquirySelect+` where e.seller_id = $1 order by (e.answered_at is not null), e.created_at desc limit 200`, sellerID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Enquiry])
}

// UnansweredCount is how many questions wait for the seller.
func (s *Store) UnansweredCount(ctx context.Context, sellerID int64) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `select count(*) from enquiries where seller_id = $1 and answered_at is null`, sellerID).Scan(&n)
	return n, err
}

// BuyerEnquiries lists a buyer's own questions, newest first.
func (s *Store) BuyerEnquiries(ctx context.Context, buyerID int64) ([]Enquiry, error) {
	rows, _ := s.DB.Query(ctx, enquirySelect+` where e.buyer_id = $1 order by e.created_at desc limit 200`, buyerID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Enquiry])
}

// ProductAnswers lists the answered questions shown on a product page, newest answer first.
func (s *Store) ProductAnswers(ctx context.Context, productID int64) ([]Enquiry, error) {
	rows, _ := s.DB.Query(ctx, enquirySelect+` where e.product_id = $1 and e.answered_at is not null order by e.answered_at desc limit 20`, productID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Enquiry])
}
