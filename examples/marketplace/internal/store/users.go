package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// User is an account. Role is buyer, seller or admin; a seller also has a Seller row.
type User struct {
	ID        int64     `db:"id"`
	Email     string    `db:"email"`
	Name      string    `db:"name"`
	PassHash  string    `db:"pass_hash"`
	Role      string    `db:"role"`
	CreatedAt time.Time `db:"created_at"`
}

const userCols = `id, email, name, pass_hash, role, created_at`

// CreateUser stores an account. The email is lower-cased; a taken one is ErrConflict.
func (s *Store) CreateUser(ctx context.Context, email, name, passHash, role string) (User, error) {
	rows, _ := s.DB.Query(ctx, `insert into users (email, name, pass_hash, role) values ($1,$2,$3,$4) returning `+userCols,
		strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(name), passHash, role)
	u, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[User])
	if isUnique(err) {
		return User{}, ErrConflict
	}
	return u, err
}

// UserByEmail finds an account by its email.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	rows, _ := s.DB.Query(ctx, `select `+userCols+` from users where email = $1`, strings.ToLower(strings.TrimSpace(email)))
	u, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[User])
	return u, notFound(err)
}

// User finds an account by id.
func (s *Store) User(ctx context.Context, id int64) (User, error) {
	rows, _ := s.DB.Query(ctx, `select `+userCols+` from users where id = $1`, id)
	u, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[User])
	return u, notFound(err)
}

// SetRole changes an account's role.
func (s *Store) SetRole(ctx context.Context, id int64, role string) error {
	_, err := s.DB.Exec(ctx, `update users set role = $2 where id = $1`, id, role)
	return err
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// NewToken returns 32 random bytes as URL-safe text.
func NewToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// CreateSession returns a token for the account, valid for ttl. Only its hash is stored.
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	tok := NewToken()
	_, err := s.DB.Exec(ctx, `insert into sessions (token_hash, user_id, expires_at) values ($1,$2,$3)`, hashToken(tok), userID, now().Add(ttl))
	return tok, err
}

// SessionUser returns the account a live session token belongs to.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	rows, _ := s.DB.Query(ctx, `select u.id, u.email, u.name, u.pass_hash, u.role, u.created_at from sessions s join users u on u.id = s.user_id
		where s.token_hash = $1 and s.expires_at > now()`, hashToken(token))
	u, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[User])
	return u, notFound(err)
}

// DeleteSession signs a token out.
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.DB.Exec(ctx, `delete from sessions where token_hash = $1`, hashToken(token))
	return err
}

// Seller is a storefront.
type Seller struct {
	ID           int64     `db:"id"`
	UserID       int64     `db:"user_id"`
	Slug         string    `db:"slug"`
	Name         string    `db:"name"`
	Tagline      string    `db:"tagline"`
	About        string    `db:"about"`
	Location     string    `db:"location"`
	ContactEmail string    `db:"contact_email"`
	Accent       string    `db:"accent"`
	Status       string    `db:"status"` // pending, approved or suspended
	Verified     bool      `db:"verified"`
	Seeded       bool      `db:"seeded"`
	CreatedAt    time.Time `db:"created_at"`
}

const sellerCols = `id, user_id, slug, name, tagline, about, location, contact_email, accent, status, verified, seeded, created_at`

// CreateSeller opens a storefront for an account. The slug is made unique by the caller.
func (s *Store) CreateSeller(ctx context.Context, sl Seller) (Seller, error) {
	rows, _ := s.DB.Query(ctx, `insert into sellers (user_id, slug, name, tagline, about, location, contact_email, accent, status, verified, seeded)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) returning `+sellerCols,
		sl.UserID, sl.Slug, sl.Name, sl.Tagline, sl.About, sl.Location, sl.ContactEmail, orDefault(sl.Accent, "#2f4a3a"), orDefault(sl.Status, "pending"), sl.Verified, sl.Seeded)
	out, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Seller])
	if isUnique(err) {
		return Seller{}, ErrConflict
	}
	return out, err
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// SellerByUser returns the storefront an account owns.
func (s *Store) SellerByUser(ctx context.Context, userID int64) (Seller, error) {
	rows, _ := s.DB.Query(ctx, `select `+sellerCols+` from sellers where user_id = $1`, userID)
	out, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Seller])
	return out, notFound(err)
}

// SellerBySlug returns a storefront by its address.
func (s *Store) SellerBySlug(ctx context.Context, slug string) (Seller, error) {
	rows, _ := s.DB.Query(ctx, `select `+sellerCols+` from sellers where slug = $1`, slug)
	out, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Seller])
	return out, notFound(err)
}

// Seller returns a storefront by id.
func (s *Store) Seller(ctx context.Context, id int64) (Seller, error) {
	rows, _ := s.DB.Query(ctx, `select `+sellerCols+` from sellers where id = $1`, id)
	out, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Seller])
	return out, notFound(err)
}

// Sellers lists storefronts; status "" lists all. Approved ones first, newest last.
func (s *Store) Sellers(ctx context.Context, status string) ([]Seller, error) {
	rows, _ := s.DB.Query(ctx, `select `+sellerCols+` from sellers where ($1 = '' or status = $1) order by (status = 'approved') desc, name`, status)
	return pgx.CollectRows(rows, pgx.RowToStructByName[Seller])
}

// UpdateSeller changes the fields a seller edits.
func (s *Store) UpdateSeller(ctx context.Context, id int64, name, tagline, about, location, contact, accent string) error {
	_, err := s.DB.Exec(ctx, `update sellers set name=$2, tagline=$3, about=$4, location=$5, contact_email=$6, accent=$7 where id=$1`,
		id, name, tagline, about, location, contact, accent)
	return err
}

// SetSellerStatus approves or suspends a storefront; verified marks the admin's identity check.
func (s *Store) SetSellerStatus(ctx context.Context, id int64, status string, verified bool) error {
	_, err := s.DB.Exec(ctx, `update sellers set status = $2, verified = $3 where id = $1`, id, status, verified)
	return err
}

// Setting reads a stored setting ("" if unset).
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.DB.QueryRow(ctx, `select value from settings where key = $1`, key).Scan(&v)
	if err != nil && notFound(err) == ErrNotFound {
		return "", nil
	}
	return v, err
}

// SetSetting stores a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.Exec(ctx, `insert into settings (key, value) values ($1,$2) on conflict (key) do update set value = $2`, key, value)
	return err
}
