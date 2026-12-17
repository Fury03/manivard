package store

import "fmt"

// Delivery methods. Delivery is charged per seller, because each seller ships its own parcel.
type DeliveryMethod struct {
	Slug     string
	Name     string
	Cents    int64
	Estimate string
}

// Delivery methods the marketplace offers.
var DeliveryMethods = []DeliveryMethod{
	{"standard", "Standard delivery", 600, "3 to 7 working days after the seller ships"},
	{"express", "Express delivery", 1400, "1 to 3 working days after the seller ships"},
}

// FreeStandardOver is the seller subtotal above which standard delivery is free.
const FreeStandardOver = 7500

// FeePercent is the marketplace's fee on a seller's item subtotal.
const FeePercent = 6

// DeliveryMethodBySlug finds a method.
func DeliveryMethodBySlug(slug string) (DeliveryMethod, bool) {
	for _, d := range DeliveryMethods {
		if d.Slug == slug {
			return d, true
		}
	}
	return DeliveryMethod{}, false
}

// DeliveryCents is what one seller's parcel costs by method.
func DeliveryCents(m DeliveryMethod, sellerSubtotal int64) int64 {
	if m.Slug == "standard" && sellerSubtotal >= FreeStandardOver {
		return 0
	}
	return m.Cents
}

// FeeCents is the marketplace's fee on a seller's item subtotal, rounded down.
func FeeCents(subtotal int64) int64 { return subtotal * FeePercent / 100 }

// Money formats US cents as "$12.50".
func Money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
