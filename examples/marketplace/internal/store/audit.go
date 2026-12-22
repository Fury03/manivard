package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuditEntry is one admin action.
type AuditEntry struct {
	ID         int64     `db:"id"`
	At         time.Time `db:"at"`
	ActorID    int64     `db:"actor_id"`
	ActorName  string    `db:"actor_name"`
	Action     string    `db:"action"`
	TargetType string    `db:"target_type"`
	TargetID   string    `db:"target_id"`
	Detail     string    `db:"detail"`
}

// Audit records an admin action. The log is append-only.
func (s *Store) Audit(ctx context.Context, actorID int64, action, targetType, targetID, detail string) error {
	_, err := s.DB.Exec(ctx, `insert into audit_log (actor_id, action, target_type, target_id, detail) values ($1, $2, $3, $4, $5)`,
		actorID, action, targetType, targetID, detail)
	return err
}

// AuditLog returns the newest entries first.
func (s *Store) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, _ := s.DB.Query(ctx, `select a.id, a.at, a.actor_id, u.name as actor_name, a.action, a.target_type, a.target_id, a.detail
		from audit_log a join users u on u.id = a.actor_id order by a.at desc, a.id desc limit $1`, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[AuditEntry])
}

// UserRow is an account as the admin's user list shows it.
type UserRow struct {
	ID        int64     `db:"id"`
	Name      string    `db:"name"`
	Email     string    `db:"email"`
	Role      string    `db:"role"`
	CreatedAt time.Time `db:"created_at"`
	Orders    int       `db:"orders"`
	ShopName  string    `db:"shop_name"`
}

// AdminUsers lists accounts newest first, with how many orders each has placed.
func (s *Store) AdminUsers(ctx context.Context, limit int) ([]UserRow, error) {
	rows, _ := s.DB.Query(ctx, `select u.id, u.name, u.email, u.role, u.created_at,
		(select count(*)::int from orders o where o.user_id = u.id) as orders,
		coalesce((select s.name from sellers s where s.user_id = u.id), '') as shop_name
		from users u order by u.created_at desc, u.id desc limit $1`, limit)
	return pgx.CollectRows(rows, pgx.RowToStructByName[UserRow])
}
