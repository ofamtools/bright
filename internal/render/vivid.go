package render

import (
	"math"

	"ofam.dev/o-term/vt"
)

// tone is a colour as the eye sees it (OKLCH): how light it is, how strong, and which hue.
type tone struct{ light, strong, hue float64 }

// blendVivid goes from one colour to another around the colour circle, the short way. Halfway
// is a colour as strong as both, where a mix of red, green and blue parts turns grey or muddy.
func blendVivid(from, to vt.Color, way float64) vt.Color {
	if way <= 0 || from == to || !from.IsRGB() || !to.IsRGB() {
		return from
	}
	return toneOf(from).towards(toneOf(to), way).color()
}

func (t tone) towards(o tone, way float64) tone {
	const grey = 0.02 // a colour this weak has no hue of its own
	if t.strong < grey {
		t.hue = o.hue
	}
	if o.strong < grey {
		o.hue = t.hue
	}
	mix := func(x, y float64) float64 { return x + (y-x)*way }
	turn := math.Remainder(o.hue-t.hue, 2*math.Pi)
	return tone{mix(t.light, o.light), mix(t.strong, o.strong), t.hue + turn*way}
}

func toneOf(c vt.Color) tone {
	part := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	cr, cg, cb := c.Components()
	r, g, b := part(cr), part(cg), part(cb)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	x := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	y := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	return tone{0.2104542553*l + 0.7936177850*m - 0.0040720468*s, math.Hypot(x, y), math.Atan2(y, x)}
}

// color is the tone on a screen. One that no screen can show is only as strong as one can.
func (t tone) color() vt.Color {
	c, ok := t.onScreen()
	if ok {
		return c
	}
	least, most := 0.0, t.strong
	for range 14 {
		t.strong = (least + most) / 2
		if _, ok := t.onScreen(); ok {
			least = t.strong
		} else {
			most = t.strong
		}
	}
	t.strong = least
	c, _ = t.onScreen()
	return c
}

func (t tone) onScreen() (vt.Color, bool) {
	x, y := t.strong*math.Cos(t.hue), t.strong*math.Sin(t.hue)
	l := math.Pow(t.light+0.3963377774*x+0.2158037573*y, 3)
	m := math.Pow(t.light-0.1055613458*x-0.0638541728*y, 3)
	s := math.Pow(t.light-0.0894841775*x-1.2914855480*y, 3)
	fits := true
	part := func(v float64) uint8 {
		if v < -1e-5 || v > 1+1e-5 {
			fits = false
		}
		v = max(0, min(1, v))
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		return uint8(math.Round(v * 255))
	}
	c := vt.RGB(part(4.0767416621*l-3.3077115913*m+0.2309699292*s), part(-1.2684380046*l+2.6097574011*m-0.3413193965*s), part(-0.0041960863*l-0.7034186147*m+1.7076147010*s))
	return c, fits
}
