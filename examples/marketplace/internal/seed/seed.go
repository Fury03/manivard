// Package seed fills an empty marketplace with a demonstration catalogue so it can be browsed
// and bought from. Everything here is invented for the demo: the sellers, their products and
// their descriptions. It is flagged as seeded in the database and labelled in the pages, there
// are no reviews, and no seeded account can sign in except the demo accounts when demo mode is on.
package seed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"github.com/Fury03/manivard/examples/marketplace/internal/store"
)

// Options say which accounts can sign in.
type Options struct {
	// DemoPassword, if set, is the password of the demo buyer and the demo seller account.
	DemoPassword string
	// AdminEmail and AdminPassword create an admin account when both are set.
	AdminEmail, AdminPassword string
}

// Demo account addresses.
const (
	DemoBuyer  = "buyer@kettle-and-kiln.example"
	DemoSeller = "maker@kettle-and-kiln.example"
)

type item struct {
	title, category, art, color, desc, specs string
	price                                    int64
	variants                                 []store.Variant
}

type shop struct {
	slug, name, tagline, about, location string
	verified                             bool
	accent                               string
	demoLogin                            bool
	items                                []item
}

func v(name string, stock int) store.Variant { return store.Variant{Name: name, Stock: stock} }

var shops = []shop{
	{slug: "clay-house", name: "Clay House", tagline: "Stoneware made in small batches", location: "Porto, Portugal", verified: true, accent: "#9c4a2f", demoLogin: true,
		about: "Clay House is a two-person pottery. Everything is thrown on the wheel, glazed in the studio and fired in the same kiln, so no two pieces match exactly. We ship from the studio on weekdays.",
		items: []item{
			{"Speckled stoneware mug", "ceramics", "mug", "#b5654a", "A 350 ml mug thrown by hand and glazed inside and out. The speckle comes from iron in the clay and shows differently on every piece.", "Capacity: 350 ml\nMaterial: stoneware\nDishwasher and microwave safe\nHandmade: expect small differences", 2400, []store.Variant{v("Oat", 14), v("Charcoal", 9), v("Sage", 2)}},
			{"Nesting bowl set of three", "ceramics", "bowl", "#8a9a7b", "Three bowls that stack inside one another: small for dips, medium for rice, large for salad. Matte glaze inside, bare clay foot.", "Diameters: 12, 16 and 20 cm\nMaterial: stoneware\nDishwasher safe", 5800, []store.Variant{v("Moss", 8), v("Cream", 6)}},
			{"Tall bud vase", "ceramics", "vase", "#5d6b73", "A narrow vase for a few stems. The glaze pools darker at the shoulder where it was dipped.", "Height: 22 cm\nOpening: 3 cm\nMaterial: stoneware\nWaterproof glaze inside", 3600, []store.Variant{v("Slate", 7)}},
			{"Dinner plate, pair", "ceramics", "plate", "#c79a3b", "Two 26 cm dinner plates with a wide rim and a soft ochre glaze. Sold as a pair.", "Diameter: 26 cm\nMaterial: stoneware\nOven safe to 200 C", 6200, []store.Variant{v("Ochre", 5)}},
		}},
	{slug: "studio-north", name: "Studio North", tagline: "Leather and waxed canvas, made to be repaired", location: "Leeds, United Kingdom", verified: true, accent: "#2b2f36",
		about: "Studio North makes bags and small leather goods in a workshop of four. Stitching is done in saddle stitch, which stays tight if a thread wears, and we repair anything we sold for a flat fee.",
		items: []item{
			{"Leather everyday bag", "bags", "bag", "#7a4a2b", "A structured shoulder bag in vegetable-tanned leather with a cotton lining and one zipped pocket. It darkens as it ages.", "Size: 32 x 26 x 10 cm\nLeather: vegetable-tanned\nLining: cotton\nStrap drop: 28 cm", 13800, []store.Variant{v("Tan", 4), v("Black", 3)}},
			{"Waxed canvas tote", "bags", "tote", "#2f4a3a", "A roomy tote in waxed canvas with leather handles, made to carry books or a week's shopping. Re-wax it when it starts to look dry.", "Size: 40 x 36 x 12 cm\nMaterial: waxed cotton canvas\nHandles: leather", 6500, []store.Variant{v("Forest", 12), v("Sand", 10)}},
			{"Card holder", "bags", "pouch", "#9c4a2f", "A slim holder for four cards and a fold of notes. Edges are burnished by hand.", "Size: 10 x 7.5 cm\nHolds: 4 cards\nLeather: vegetable-tanned", 3400, []store.Variant{v("Rust", 18), v("Ink", 15)}},
			{"Zip pouch", "bags", "pouch", "#c9b79c", "A small zipped pouch for cables, pens or make-up, in washed canvas with a leather pull.", "Size: 20 x 12 cm\nMaterial: washed cotton canvas", 2800, []store.Variant{v("Oat", 25)}},
		}},
	{slug: "loom-and-lantern", name: "Loom & Lantern", tagline: "Woven and printed textiles for the home", location: "Oaxaca, Mexico", accent: "#6b4458",
		about: "Loom & Lantern works with a small group of weavers and a block printer. Cloth is woven on foot looms and dyed in small lots, so colours can vary a little between orders.",
		items: []item{
			{"Wool throw blanket", "textiles", "fold", "#6b4458", "A heavy woven throw in undyed and plum wool, finished with a knotted fringe.", "Size: 130 x 180 cm\nMaterial: 100% wool\nCare: dry clean or hand wash cold", 12000, []store.Variant{v("Plum stripe", 6)}},
			{"Linen tea towels, set of two", "textiles", "fold", "#8a9a7b", "Two stonewashed linen towels that dry fast and soften with use.", "Size: 50 x 70 cm each\nMaterial: 100% linen\nMachine wash 40 C", 2600, []store.Variant{v("Sage", 20), v("Natural", 16)}},
			{"Block-printed cushion cover", "textiles", "cushion", "#c79a3b", "A cotton cushion cover hand-printed with carved wooden blocks. Concealed zip; insert not included.", "Size: 45 x 45 cm\nMaterial: cotton\nInsert not included", 3800, []store.Variant{v("Ochre", 11), v("Indigo", 8)}},
			{"Merino scarf", "textiles", "fold", "#5d6b73", "A long, light merino scarf in a twill weave that sits flat under a coat.", "Size: 30 x 190 cm\nMaterial: 100% merino wool", 7200, []store.Variant{v("Slate", 9), v("Oat", 7)}},
		}},
	{slug: "paper-orchard", name: "Paper Orchard", tagline: "Letterpress and stationery", location: "Portland, United States", accent: "#2f4a3a",
		about: "Paper Orchard prints on a 1950s tabletop press. Notebooks are sewn by hand from recycled stock; cards are printed one colour at a time.",
		items: []item{
			{"Lay-flat notebook", "stationery", "notebook", "#2f4a3a", "A sewn notebook that opens flat, with 128 pages of 100 gsm recycled paper and a cloth-covered spine.", "Size: A5\nPages: 128, dot grid\nPaper: 100 gsm recycled", 1800, []store.Variant{v("Forest", 40), v("Clay", 30)}},
			{"Pencil set of twelve", "stationery", "pencils", "#c79a3b", "Twelve cedar pencils, HB, with a matte lacquer and a brass ferrule. Sharpened at both ends.", "Count: 12\nGrade: HB\nWood: cedar", 1500, []store.Variant{v("Natural", 60)}},
			{"Weekly desk planner", "stationery", "notebook", "#9c4a2f", "A tear-off weekly planner for 52 weeks with a notes column and a sturdy backing board.", "Size: A4\nSheets: 52 weeks\nPaper: 90 gsm", 2200, []store.Variant{v("Rust", 22)}},
			{"Letterpress card set", "stationery", "cards", "#6b4458", "Eight blank letterpress cards with envelopes, two each of four designs.", "Count: 8 cards with envelopes\nSize: A6\nPaper: 300 gsm cotton", 2000, []store.Variant{v("Mixed", 35)}},
		}},
	{slug: "ash-and-ember", name: "Ash & Ember", tagline: "Kitchen tools turned and carved from local wood", location: "Vermont, United States", verified: true, accent: "#7a4a2b",
		about: "Ash & Ember is one woodworker and a lathe. Boards, spoons and pins are made from trees that came down locally, finished with food-safe oil, and signed on the underside.",
		items: []item{
			{"Ash serving board", "kitchen", "board", "#c9b79c", "A long serving board in oiled ash with a leather hang loop. Good for bread, cheese or a quick supper for two.", "Size: 45 x 20 x 2 cm\nWood: ash\nFinish: food-safe oil\nHand wash only", 5400, []store.Variant{v("Natural", 7)}},
			{"Walnut spoon set", "kitchen", "spoons", "#5a3b26", "Three spoons in walnut: stirring, serving and tasting. Sanded smooth and oiled.", "Count: 3\nLength: 25 to 32 cm\nWood: walnut", 3200, []store.Variant{v("Walnut", 12)}},
			{"Rolling pin", "kitchen", "pin", "#b5654a", "A one-piece cherry rolling pin without handles, 5 cm across, for pastry and pasta.", "Length: 45 cm\nDiameter: 5 cm\nWood: cherry", 2800, []store.Variant{v("Cherry", 10)}},
			{"Oiled chopping block", "kitchen", "board", "#7a4a2b", "A thick end-grain block in maple and walnut. Heavy enough to stay put while you chop.", "Size: 30 x 25 x 5 cm\nWood: maple and walnut\nWeight: 3.4 kg", 6800, []store.Variant{v("Maple and walnut", 3)}},
		}},
	{slug: "wick-and-wild", name: "Wick & Wild", tagline: "Candles and room scents", location: "Hobart, Australia", accent: "#8a9a7b",
		about: "Wick & Wild pours soy candles in reused jars and blends room sprays from essential oils. Every batch is small, and the label says the date it was poured.",
		items: []item{
			{"Soy candle, fig", "home", "candle", "#8a9a7b", "A fig and green leaf scent in a 220 g soy candle with a cotton wick. Burns for about 40 hours.", "Weight: 220 g\nWax: soy\nBurn time: about 40 hours", 2800, []store.Variant{v("220 g", 18)}},
			{"Soy candle, cedar", "home", "candle", "#7a4a2b", "A dry cedar and smoke scent in a 220 g soy candle. Trim the wick to 5 mm before each burn.", "Weight: 220 g\nWax: soy\nBurn time: about 40 hours", 2800, []store.Variant{v("220 g", 14)}},
			{"Linen room spray", "home", "bottle", "#5d6b73", "A light spray for linens and rooms, with lavender and bergamot. Shake before use.", "Volume: 100 ml\nBottle: glass\nScent: lavender, bergamot", 2200, []store.Variant{v("100 ml", 24)}},
			{"Matchbox set", "home", "box", "#9c4a2f", "Three matchboxes with long matches for candles and the stove, in a printed sleeve.", "Count: 3 boxes, about 45 matches each", 1400, []store.Variant{v("Set of three", 30)}},
		}},
}

func randomHash() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	h, _ := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(b)), bcrypt.DefaultCost)
	return string(h)
}

func hash(p string) string {
	h, _ := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	return string(h)
}

// Run seeds an empty database; it does nothing if any seller exists.
func Run(ctx context.Context, st *store.Store, o Options) error {
	existing, err := st.Sellers(ctx, "")
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return ensureAccounts(ctx, st, o)
	}
	for i, sh := range shops {
		pass := randomHash()
		email := fmt.Sprintf("seller-%s@kettle-and-kiln.example", sh.slug)
		if sh.demoLogin && o.DemoPassword != "" {
			email, pass = DemoSeller, hash(o.DemoPassword)
		}
		u, err := st.CreateUser(ctx, email, sh.name, pass, "seller")
		if err != nil {
			return fmt.Errorf("seed %s: %w", sh.name, err)
		}
		sl, err := st.CreateSeller(ctx, store.Seller{UserID: u.ID, Slug: sh.slug, Name: sh.name, Tagline: sh.tagline, About: sh.about, Location: sh.location,
			ContactEmail: email, Accent: sh.accent, Status: "approved", Verified: sh.verified, Seeded: true})
		if err != nil {
			return fmt.Errorf("seed %s: %w", sh.name, err)
		}
		for j, it := range sh.items {
			slug := slugify(it.title)
			if _, err := st.CreateProduct(ctx, store.Product{SellerID: sl.ID, Slug: slug, Title: it.title, Description: it.desc, Specs: it.specs, Category: it.category,
				PriceCents: it.price, Status: "published", Art: it.art, ArtColor: trimHash(it.color), Seeded: true}, it.variants); err != nil {
				return fmt.Errorf("seed %s: %w", it.title, err)
			}
			_ = i + j
		}
	}
	return ensureAccounts(ctx, st, o)
}

func ensureAccounts(ctx context.Context, st *store.Store, o Options) error {
	if o.DemoPassword != "" {
		if _, err := st.UserByEmail(ctx, DemoBuyer); err != nil {
			if _, err := st.CreateUser(ctx, DemoBuyer, "Demo Buyer", hash(o.DemoPassword), "buyer"); err != nil {
				return err
			}
		}
	}
	if o.AdminEmail != "" && o.AdminPassword != "" {
		if _, err := st.UserByEmail(ctx, o.AdminEmail); err != nil {
			if _, err := st.CreateUser(ctx, o.AdminEmail, "Marketplace admin", hash(o.AdminPassword), "admin"); err != nil {
				return err
			}
		}
	}
	return nil
}

func trimHash(s string) string {
	if len(s) > 0 && s[0] == '#' {
		return s[1:]
	}
	return s
}

func slugify(s string) string {
	out := make([]byte, 0, len(s))
	dash := false
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
			fallthrough
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			out = append(out, c)
			dash = false
		default:
			if !dash && len(out) > 0 {
				out = append(out, '-')
			}
			dash = true
		}
	}
	for len(out) > 0 && out[len(out)-1] == '-' {
		out = out[:len(out)-1]
	}
	return string(out)
}
