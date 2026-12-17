package web

import (
	"fmt"
	"strconv"
	"strings"
)

// The seeded catalogue has no photographs: each listing is drawn from its kind and colour,
// flat, on a tint of that colour. A seller who uploads photos replaces the drawing.

type rgb struct{ r, g, b int }

func parseHex(s string) (rgb, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return rgb{}, false
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return rgb{}, false
	}
	return rgb{int(n >> 16 & 255), int(n >> 8 & 255), int(n & 255)}, true
}

func (c rgb) mix(o rgb, t float64) rgb {
	m := func(a, b int) int { return int(float64(a)*(1-t) + float64(b)*t + 0.5) }
	return rgb{m(c.r, o.r), m(c.g, o.g), m(c.b, o.b)}
}

func (c rgb) hex() string { return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b) }

var (
	white = rgb{255, 255, 255}
	black = rgb{20, 18, 15}
)

// artSVG draws a product kind in a colour on a 400 by 400 canvas.
func artSVG(kind, color string) string {
	c, ok := parseHex(color)
	if !ok {
		c = rgb{181, 101, 74}
	}
	bg := c.mix(rgb{246, 242, 234}, 0.82).hex()
	base, light, dark, shadow := c.hex(), c.mix(white, 0.35).hex(), c.mix(black, 0.35).hex(), c.mix(rgb{246, 242, 234}, 0.55).hex()
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 400" role="img" aria-label="%s"><rect width="400" height="400" fill="%s"/>`, kind, bg)
	// A shelf line the object stands on, and its shadow.
	fmt.Fprintf(&b, `<ellipse cx="200" cy="330" rx="118" ry="9" fill="%s"/>`, shadow)
	p := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	switch kind {
	case "mug":
		p(`<path d="M120 150h140v120a40 40 0 0 1-40 40h-60a40 40 0 0 1-40-40z" fill="%s"/>`, base)
		p(`<path d="M260 180h18a32 32 0 0 1 0 64h-18v-16h16a16 16 0 0 0 0-32h-16z" fill="%s"/>`, dark)
		p(`<rect x="120" y="150" width="140" height="14" rx="7" fill="%s"/>`, light)
		p(`<circle cx="160" cy="220" r="3" fill="%s"/><circle cx="198" cy="250" r="2.5" fill="%s"/><circle cx="225" cy="205" r="3" fill="%s"/><circle cx="175" cy="275" r="2" fill="%s"/>`, dark, dark, dark, dark)
	case "bowl":
		p(`<path d="M90 200h220a110 110 0 0 1-220 0z" fill="%s"/>`, base)
		p(`<ellipse cx="200" cy="200" rx="110" ry="14" fill="%s"/>`, dark)
		p(`<rect x="160" y="314" width="80" height="10" rx="5" fill="%s"/>`, dark)
	case "vase":
		p(`<path d="M175 90h50v50c40 30 60 70 60 120a56 56 0 0 1-56 56h-58a56 56 0 0 1-56-56c0-50 20-90 60-120z" fill="%s"/>`, base)
		p(`<rect x="168" y="82" width="64" height="14" rx="7" fill="%s"/>`, dark)
		p(`<path d="M135 240c40 22 90 22 130 0" stroke="%s" stroke-width="5" fill="none"/>`, light)
	case "plate":
		p(`<ellipse cx="200" cy="260" rx="150" ry="40" fill="%s"/>`, base)
		p(`<ellipse cx="200" cy="256" rx="112" ry="27" fill="%s"/>`, light)
		p(`<ellipse cx="200" cy="256" rx="112" ry="27" fill="none" stroke="%s" stroke-width="3"/>`, dark)
	case "bag":
		p(`<path d="M150 150c0-50 100-50 100 0" stroke="%s" stroke-width="12" fill="none" stroke-linecap="round"/>`, dark)
		p(`<path d="M95 150h210l24 160a14 14 0 0 1-14 16H85a14 14 0 0 1-14-16z" fill="%s"/>`, base)
		p(`<path d="M95 150h210l6 40H89z" fill="%s"/>`, dark)
		p(`<rect x="184" y="184" width="32" height="30" rx="5" fill="%s"/>`, light)
	case "tote":
		p(`<path d="M140 150c0-70 120-70 120 0" stroke="%s" stroke-width="12" fill="none" stroke-linecap="round"/>`, dark)
		p(`<path d="M100 150h200l14 170H86z" fill="%s"/>`, base)
		p(`<rect x="100" y="150" width="200" height="12" fill="%s"/>`, light)
		p(`<rect x="160" y="210" width="80" height="60" rx="3" fill="none" stroke="%s" stroke-width="4"/>`, light)
	case "pouch":
		p(`<path d="M90 190a20 20 0 0 1 20-20h180a20 20 0 0 1 20 20v100a20 20 0 0 1-20 20H110a20 20 0 0 1-20-20z" fill="%s"/>`, base)
		p(`<rect x="90" y="170" width="220" height="22" rx="10" fill="%s"/>`, dark)
		p(`<rect x="184" y="160" width="14" height="40" rx="6" fill="%s"/>`, light)
		p(`<path d="M120 240h160" stroke="%s" stroke-width="4" stroke-dasharray="10 8"/>`, light)
	case "fold":
		for i := 0; i < 4; i++ {
			col := base
			if i%2 == 1 {
				col = light
			}
			p(`<rect x="90" y="%d" width="220" height="50" rx="6" fill="%s"/>`, 130+i*46, col)
		}
		p(`<rect x="90" y="130" width="14" height="184" fill="%s" opacity=".5"/><rect x="296" y="130" width="14" height="184" fill="%s" opacity=".5"/>`, dark, dark)
	case "cushion":
		p(`<path d="M100 120c60-18 140-18 200 0 14 60 14 120 0 180-60 18-140 18-200 0-14-60-14-120 0-180z" fill="%s"/>`, base)
		p(`<path d="M120 150c50 -10 110-10 160 0M120 270c50 10 110 10 160 0" stroke="%s" stroke-width="4" fill="none"/>`, light)
		p(`<circle cx="200" cy="210" r="16" fill="%s"/>`, dark)
	case "notebook":
		p(`<rect x="120" y="80" width="170" height="240" rx="8" fill="%s"/>`, base)
		p(`<rect x="120" y="80" width="26" height="240" rx="6" fill="%s"/>`, dark)
		p(`<rect x="170" y="130" width="90" height="12" rx="3" fill="%s"/><rect x="170" y="154" width="60" height="8" rx="3" fill="%s"/>`, light, light)
		p(`<rect x="290" y="96" width="10" height="208" rx="3" fill="%s"/>`, shadow)
	case "pencils":
		cols := []string{base, dark, light, base, dark, light}
		for i, col := range cols {
			x := 110 + i*34
			p(`<rect x="%d" y="110" width="26" height="170" fill="%s"/><path d="M%d 280h26l-13 34z" fill="#e8dcc6"/><path d="M%d 306h26l-13-0z" fill="%s"/>`, x, col, x, x, dark)
			p(`<rect x="%d" y="110" width="26" height="14" fill="%s" opacity=".6"/>`, x, dark)
		}
	case "cards":
		p(`<rect x="130" y="110" width="160" height="210" rx="6" fill="%s" transform="rotate(-6 210 215)"/>`, light)
		p(`<rect x="120" y="100" width="160" height="210" rx="6" fill="%s"/>`, base)
		p(`<rect x="146" y="140" width="108" height="64" rx="3" fill="none" stroke="%s" stroke-width="4"/>`, light)
		p(`<rect x="146" y="226" width="70" height="8" rx="3" fill="%s"/><rect x="146" y="246" width="48" height="8" rx="3" fill="%s"/>`, light, light)
	case "board":
		p(`<path d="M110 140h150a50 50 0 0 1 50 50v20a50 50 0 0 1-50 50H110a30 30 0 0 1-30-30v-60a30 30 0 0 1 30-30z" fill="%s" transform="translate(0 20)"/>`, base)
		p(`<circle cx="124" cy="200" r="11" fill="%s" transform="translate(0 20)"/>`, dark)
		p(`<path d="M170 170c30 12 60 12 100 0M170 210c30 12 60 12 100 0" stroke="%s" stroke-width="4" fill="none" transform="translate(0 20)"/>`, light)
	case "spoons":
		for i, rot := range []int{-14, 0, 14} {
			p(`<g transform="rotate(%d 200 330)"><ellipse cx="200" cy="120" rx="36" ry="52" fill="%s"/><rect x="190" y="160" width="20" height="170" rx="10" fill="%s"/></g>`, rot, []string{base, dark, base}[i], []string{base, dark, base}[i])
		}
	case "pin":
		p(`<rect x="130" y="170" width="140" height="60" rx="30" fill="%s" transform="rotate(-18 200 200)"/>`, base)
		p(`<rect x="66" y="190" width="70" height="22" rx="11" fill="%s" transform="rotate(-18 200 200)"/><rect x="264" y="190" width="70" height="22" rx="11" fill="%s" transform="rotate(-18 200 200)"/>`, dark, dark)
	case "candle":
		p(`<path d="M200 96c18 22 18 36 0 46-18-10-18-24 0-46z" fill="%s"/>`, light)
		p(`<rect x="197" y="138" width="6" height="22" fill="%s"/>`, dark)
		p(`<path d="M130 170h140v130a20 20 0 0 1-20 20h-100a20 20 0 0 1-20-20z" fill="%s"/>`, base)
		p(`<rect x="130" y="170" width="140" height="22" rx="8" fill="%s"/>`, light)
		p(`<rect x="160" y="232" width="80" height="44" rx="4" fill="none" stroke="%s" stroke-width="3"/>`, light)
	case "bottle":
		p(`<rect x="182" y="84" width="36" height="40" rx="4" fill="%s"/><rect x="190" y="64" width="20" height="24" rx="3" fill="%s"/>`, dark, dark)
		p(`<path d="M170 124h60l30 60v110a24 24 0 0 1-24 24H164a24 24 0 0 1-24-24V184z" fill="%s"/>`, base)
		p(`<rect x="164" y="214" width="72" height="60" rx="4" fill="%s"/>`, light)
	case "box":
		p(`<rect x="110" y="150" width="180" height="130" rx="6" fill="%s"/>`, base)
		p(`<rect x="110" y="150" width="180" height="34" rx="6" fill="%s"/>`, dark)
		p(`<rect x="150" y="206" width="100" height="50" rx="3" fill="%s"/>`, light)
	default:
		p(`<circle cx="200" cy="210" r="90" fill="%s"/>`, base)
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// ArtKinds lists the drawings the seller's form offers.
var ArtKinds = []string{"mug", "bowl", "vase", "plate", "bag", "tote", "pouch", "fold", "cushion", "notebook", "pencils", "cards", "board", "spoons", "pin", "candle", "bottle", "box"}
