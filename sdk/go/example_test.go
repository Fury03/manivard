package manivard_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"

	manivard "github.com/Fury03/manivard/sdk/go"
)

// A shop: create a payment intent for an order, show its W... address, and mark the
// order paid when the signed payment_intent.paid webhook arrives.
func Example() {
	ctx := context.Background()
	c := manivard.New(os.Getenv("MANIVARD_URL"))

	pi, err := c.CreatePaymentIntent(ctx, manivard.PaymentIntentParams{
		CustomerID: "shop-1", OrderID: "A-1001", Asset: manivard.USDCTestnet, Amount: "12.5",
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("pay %s USDC to %s", pi.Display, pi.Address)

	var db *sql.DB // the shop's own database
	secret := os.Getenv("MANIVARD_WEBHOOK_SECRET")
	http.Handle("/hooks/manivard", manivard.WebhookHandler(secret, func(r *http.Request, ev manivard.Event) error {
		if ev.Type != manivard.EventPaymentIntentPaid {
			return nil
		}
		var paid struct {
			OrderID string `json:"order_id"`
		}
		if err := json.Unmarshal(ev.Data, &paid); err != nil {
			return err
		}
		// Idempotent: a redelivery of the same event changes nothing.
		_, err := db.ExecContext(r.Context(), `UPDATE orders SET status = 'paid' WHERE id = $1`, paid.OrderID)
		return err
	}))
	log.Fatal(http.ListenAndServe(":8081", nil))
}
