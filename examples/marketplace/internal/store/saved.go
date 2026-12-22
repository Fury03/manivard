package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ToggleSaved saves the product for the user, or removes it if it was saved. It reports the new state.
func (s *Store) ToggleSaved(ctx context.Context, userID, productID int64) (bool, error) {
	tag, err := s.DB.Exec(ctx, `delete from saved_items where user_id = $1 and product_id = $2`, userID, productID)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		return false, nil
	}
	_, err = s.DB.Exec(ctx, `insert into saved_items (user_id, product_id) values ($1, $2) on conflict do nothing`, userID, productID)
	return err == nil, err
}

// IsSaved reports whether the user has saved the product.
func (s *Store) IsSaved(ctx context.Context, userID, productID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(ctx, `select count(*) from saved_items where user_id = $1 and product_id = $2`, userID, productID).Scan(&n)
	return n > 0, err
}

// SavedCards lists the user's saved products that are still on sale, newest save first.
func (s *Store) SavedCards(ctx context.Context, userID int64) ([]Card, error) {
	rows, _ := s.DB.Query(ctx, cardSelect+` join saved_items si on si.product_id = p.id
		where si.user_id = $1 and p.status = 'published' and s.status = 'approved' order by si.added_at desc`, userID)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Card])
}
