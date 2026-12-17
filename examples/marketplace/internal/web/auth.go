package web

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

const sessionTTL = 14 * 24 * time.Hour

// HashPassword makes the stored form of a password.
func HashPassword(p string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	return string(b), err
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "login", http.StatusOK, map[string]any{"Title": "Sign in", "Next": localPath(r.URL.Query().Get("next")),
		"DemoPassword": s.DemoPassword})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	email, pass, next := r.FormValue("email"), r.FormValue("password"), localPath(r.FormValue("next"))
	u, err := s.Store.UserByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, "sign you in", err)
		return
	}
	// Compare even when there is no such account, so the answer takes the same time.
	hash := u.PassHash
	if hash == "" {
		hash = "$2a$10$7EqJtq98hPqEX7fNZaFWoOa5aG1kC1pGv1w1lQ6m5lq5oYV4v2yKi"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) != nil || u.ID == 0 {
		s.render(w, r, "login", http.StatusUnauthorized, map[string]any{"Title": "Sign in", "Next": next, "Email": email, "DemoPassword": s.DemoPassword,
			"Error": "That email and password do not match. Check both, or create an account."})
		return
	}
	s.startSession(w, r, u, next)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User, next string) {
	tok, err := s.Store.CreateSession(r.Context(), u.ID, sessionTTL)
	if err != nil {
		s.fail(w, r, "sign you in", err)
		return
	}
	s.setCookie(w, sessionCookie, tok, int(sessionTTL.Seconds()))
	if next == "" {
		next = map[string]string{"seller": "/seller", "admin": "/admin"}[u.Role]
	}
	if next == "" {
		next = "/account"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "register", http.StatusOK, map[string]any{"Title": "Create an account", "Next": localPath(r.URL.Query().Get("next"))})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	name, email, pass, next := strings.TrimSpace(r.FormValue("name")), strings.TrimSpace(r.FormValue("email")), r.FormValue("password"), localPath(r.FormValue("next"))
	errs := map[string]string{}
	if name == "" {
		errs["name"] = "Enter your name, so sellers know who the order is for."
	}
	if _, err := mail.ParseAddress(email); err != nil || strings.Contains(email, " ") {
		errs["email"] = "Enter an email address like name@example.com."
	}
	if len(pass) < 8 {
		errs["password"] = "Use at least 8 characters."
	}
	if len(errs) == 0 {
		hash, err := HashPassword(pass)
		if err != nil {
			s.fail(w, r, "create your account", err)
			return
		}
		u, err := s.Store.CreateUser(r.Context(), email, name, hash, "buyer")
		switch {
		case errors.Is(err, store.ErrConflict):
			errs["email"] = "There is already an account with this email. Sign in instead."
		case err != nil:
			s.fail(w, r, "create your account", err)
			return
		default:
			s.startSession(w, r, u, next)
			return
		}
	}
	s.render(w, r, "register", http.StatusUnprocessableEntity, map[string]any{"Title": "Create an account", "Next": next, "Errors": errs, "Name": name, "Email": email})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.Store.DeleteSession(r.Context(), c.Value)
	}
	s.setCookie(w, sessionCookie, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
