// Package web is the marketplace's HTTP surface: the storefront, the buyer's account, the
// seller workspace and the admin pages. It renders HTML on the server and uses a little
// script for the things a page cannot do without one (copying an address, polling payment).
package web

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Fury03/manivard/examples/marketplace/internal/payments"
	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// Config is what a Server needs.
type Config struct {
	Store *store.Store
	Pay   *payments.Gateway
	Log   *slog.Logger
	// Assets holds templates/ and static/.
	Assets fs.FS
	// PublicURL is the marketplace's own address; https makes cookies Secure.
	PublicURL string
	// ManivardURL serves the QR image, proxied so pages load from one origin.
	ManivardURL string
	// SAC is the payment asset's contract id, for the command-line hint; may be empty.
	SAC string
	// Network is "testnet" or "public", for explorer links.
	Network string
	// Demo shows the demo accounts on the sign-in page and the webhook switch.
	Demo         bool
	DemoPassword string
}

// Server serves the marketplace.
type Server struct {
	Config
	pages map[string]*template.Template
}

type ctxKey int

const userKey ctxKey = 1

// New parses the templates.
func New(c Config) (*Server, error) {
	s := &Server{Config: c, pages: map[string]*template.Template{}}
	names, err := fs.Glob(c.Assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		base := strings.TrimPrefix(n, "templates/")
		if base == "layout.html" {
			continue
		}
		t, err := template.New(base).Funcs(funcs).ParseFS(c.Assets, "templates/layout.html", "templates/partials/*.html", n)
		if err != nil {
			return nil, fmt.Errorf("web: parse %s: %w", n, err)
		}
		s.pages[strings.TrimSuffix(base, ".html")] = t
	}
	return s, nil
}

// Handler returns every route.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(s.Assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(http.FileServerFS(static), time.Hour)))
	mux.HandleFunc("GET /img/{id}", s.image)
	mux.HandleFunc("GET /art/{kind}/{color}", s.art)
	mux.HandleFunc("GET /qr", s.qr)
	mux.HandleFunc("GET /healthz", s.healthz)

	// Storefront.
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /shop", s.shop)
	mux.HandleFunc("GET /shop/{category}", s.shop)
	mux.HandleFunc("GET /p/{slug}", s.product)
	mux.HandleFunc("POST /p/{slug}/report", s.report)
	mux.HandleFunc("POST /p/{slug}/review", s.review)
	mux.HandleFunc("GET /sellers", s.sellers)
	mux.HandleFunc("GET /s/{slug}", s.sellerPage)
	for _, p := range []string{"help", "delivery", "refunds", "terms", "privacy", "fees", "about"} {
		mux.HandleFunc("GET /"+p, s.policy(p))
	}

	// Cart and checkout.
	mux.HandleFunc("GET /cart", s.cart)
	mux.HandleFunc("POST /cart/add", s.cartAdd)
	mux.HandleFunc("POST /cart/update", s.cartUpdate)
	mux.HandleFunc("GET /checkout", s.auth("", s.checkout))
	mux.HandleFunc("POST /checkout", s.auth("", s.placeOrder))
	mux.HandleFunc("GET /pay/{id}", s.auth("", s.payPage))
	mux.HandleFunc("GET /pay/{id}/status", s.auth("", s.payStatus))

	// Accounts.
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /register", s.registerPage)
	mux.HandleFunc("POST /register", s.register)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /account", s.auth("", s.account))
	mux.HandleFunc("GET /account/saved", s.auth("", s.savedPage))
	mux.HandleFunc("GET /account/notifications", s.auth("", s.notificationsPage))
	mux.HandleFunc("GET /account/enquiries", s.auth("", s.buyerEnquiries))
	mux.HandleFunc("POST /p/{slug}/ask", s.auth("", s.ask))
	mux.HandleFunc("GET /account/payments", s.auth("", s.paymentsPage))
	mux.HandleFunc("POST /saved/{slug}", s.auth("", s.toggleSaved))
	mux.HandleFunc("GET /account/orders/{id}", s.auth("", s.orderDetail))
	mux.HandleFunc("POST /account/orders/{id}/cancel", s.auth("", s.cancelOrder))
	mux.HandleFunc("POST /account/orders/{id}/dispute", s.auth("", s.openDispute))
	mux.HandleFunc("GET /disputes/{id}", s.auth("", s.disputePage))
	mux.HandleFunc("POST /disputes/{id}/messages", s.auth("", s.disputeReply))
	mux.HandleFunc("POST /disputes/{id}/resolve", s.auth("admin", s.disputeResolve))

	// Seller workspace.
	mux.HandleFunc("GET /sell", s.sellLanding)
	mux.HandleFunc("POST /sell", s.auth("", s.openStore))
	mux.HandleFunc("GET /seller", s.auth("seller", s.sellerDashboard))
	mux.HandleFunc("GET /seller/products", s.auth("seller", s.sellerProducts))
	mux.HandleFunc("GET /seller/products/new", s.auth("seller", s.productForm))
	mux.HandleFunc("POST /seller/products/new", s.auth("seller", s.productSave))
	mux.HandleFunc("GET /seller/products/{id}", s.auth("seller", s.productForm))
	mux.HandleFunc("POST /seller/products/{id}", s.auth("seller", s.productSave))
	mux.HandleFunc("POST /seller/products/{id}/status", s.auth("seller", s.productStatus))
	mux.HandleFunc("POST /seller/products/{id}/images", s.auth("seller", s.productImage))
	mux.HandleFunc("POST /seller/products/{id}/images/{img}/delete", s.auth("seller", s.productImageDelete))
	mux.HandleFunc("GET /seller/orders", s.auth("seller", s.sellerOrders))
	mux.HandleFunc("GET /seller/orders/{id}", s.auth("seller", s.sellerOrder))
	mux.HandleFunc("POST /seller/orders/{id}", s.auth("seller", s.fulfil))
	mux.HandleFunc("GET /seller/store", s.auth("seller", s.storeForm))
	mux.HandleFunc("POST /seller/store", s.auth("seller", s.storeSave))
	mux.HandleFunc("GET /seller/enquiries", s.auth("seller", s.sellerEnquiries))
	mux.HandleFunc("POST /seller/enquiries/{id}", s.auth("seller", s.answerEnquiry))
	mux.HandleFunc("GET /seller/sales", s.auth("seller", s.sellerAnalytics))
	mux.HandleFunc("GET /seller/finances", s.auth("seller", s.finances))
	mux.HandleFunc("GET /seller/disputes", s.auth("seller", s.sellerDisputes))

	// Admin.
	mux.HandleFunc("GET /admin", s.auth("admin", s.adminHome))
	mux.HandleFunc("GET /admin/sellers", s.auth("admin", s.adminSellers))
	mux.HandleFunc("POST /admin/sellers/{id}", s.auth("admin", s.adminSellerSet))
	mux.HandleFunc("GET /admin/users", s.auth("admin", s.adminUsers))
	mux.HandleFunc("GET /admin/audit", s.auth("admin", s.adminAudit))
	mux.HandleFunc("GET /admin/products", s.auth("admin", s.adminProducts))
	mux.HandleFunc("POST /admin/products/{id}", s.auth("admin", s.adminProductSet))
	mux.HandleFunc("GET /admin/orders", s.auth("admin", s.adminOrders))
	mux.HandleFunc("GET /admin/disputes", s.auth("admin", s.adminDisputes))
	mux.HandleFunc("POST /admin/orders/{id}", s.auth("admin", s.adminOrderSet))
	mux.HandleFunc("POST /admin/reports/{id}", s.auth("admin", s.adminReportClose))

	// Manivard's webhooks, and the demo switch.
	mux.Handle("POST /hooks/manivard", s.Pay.Handler())
	if s.Demo {
		mux.HandleFunc("GET /demo", s.demo)
		mux.HandleFunc("POST /demo/endpoint", s.demoEndpoint)
		mux.HandleFunc("GET /demo/state", s.demoState)
	}
	return s.secure(s.session(mux))
}

func cacheFor(h http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(d.Seconds())))
		h.ServeHTTP(w, r)
	})
}

// secure sets the response headers and refuses a cross-site form post.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if r.Method == http.MethodPost && r.URL.Path != "/hooks/manivard" {
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					http.Error(w, "This form was sent from another site, so it was not accepted. Open the marketplace and try again.", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

const sessionCookie, cartCookie = "kk_session", "kk_cart"

// session loads the signed-in account, if any, into the request.
func (s *Server) session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			if u, err := s.Store.SessionUser(r.Context(), c.Value); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), userKey, &u))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func user(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

// auth requires a signed-in account, and the role if one is named ("seller" needs a seller
// account; "admin" an admin). The admin may also open seller pages' read views only through
// the admin routes, never as a seller.
func (s *Server) auth(role string, next func(http.ResponseWriter, *http.Request, *store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := user(r)
		if u == nil {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if role == "admin" && u.Role != "admin" || role == "seller" && u.Role != "seller" {
			s.errorPage(w, r, http.StatusForbidden, "That page is not for this account", "You are signed in as "+u.Email+", which cannot open it. Sign in with the right account, or go back to the shop.")
			return
		}
		next(w, r, u)
	}
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: strings.HasPrefix(s.PublicURL, "https://")})
}

// cartID returns the visitor's cart id, making one if create is set.
func (s *Server) cartID(w http.ResponseWriter, r *http.Request, create bool) string {
	if c, err := r.Cookie(cartCookie); err == nil && len(c.Value) >= 20 {
		return c.Value
	}
	if !create {
		return ""
	}
	id := store.NewToken()
	s.setCookie(w, cartCookie, id, 60*60*24*30)
	return id
}

// render writes a page. data is the page's own values; the layout's are added.
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, status int, data map[string]any) {
	t := s.pages[name]
	if t == nil {
		http.Error(w, "no such page", http.StatusInternalServerError)
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	u := user(r)
	data["User"] = u
	data["Path"] = r.URL.Path
	data["Demo"] = s.Demo
	data["Categories"] = store.Categories
	data["Code"] = s.Pay.Code()
	data["Msg"] = r.URL.Query().Get("msg")
	data["Err"] = r.URL.Query().Get("err")
	if _, ok := data["Errors"]; !ok {
		data["Errors"] = map[string]string{}
	}
	if _, ok := data["Values"]; !ok {
		data["Values"] = map[string]string{}
	}
	if _, ok := data["Title"]; !ok {
		data["Title"] = ""
	}
	n := 0
	if id := s.cartID(w, r, false); id != "" {
		n, _ = s.Store.CartCount(r.Context(), id)
	}
	data["CartCount"] = n
	if u != nil && u.Role == "seller" {
		if sl, err := s.Store.SellerByUser(r.Context(), u.ID); err == nil {
			data["MySeller"] = sl
			if strings.HasPrefix(r.URL.Path, "/seller") {
				data["Unanswered"], _ = s.Store.UnansweredCount(r.Context(), sl.ID)
			}
		}
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		s.Log.Error("render", "page", name, "err", err)
		http.Error(w, "The page could not be drawn. Try again in a moment.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, title, text string) {
	s.render(w, r, "error", status, map[string]any{"Title": title, "Heading": title, "Text": text})
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, what string) {
	s.errorPage(w, r, http.StatusNotFound, "Not found", "There is no "+what+" at this address. Check the link, or start from the shop.")
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.Log.Error(what, "path", r.URL.Path, "err", err)
	s.errorPage(w, r, http.StatusInternalServerError, "Something went wrong", "We could not "+what+". Nothing was lost; try again in a moment.")
}

// back redirects to a local path with a notice or an error shown by the layout.
func back(w http.ResponseWriter, r *http.Request, path, kind, text string) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	http.Redirect(w, r, path+sep+kind+"="+url.QueryEscape(text), http.StatusSeeOther)
}

// localPath keeps a redirect target on this site.
func localPath(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return ""
	}
	return p
}

// healthz answers 200 when the database answers within three seconds, otherwise 503.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok"))
}
