package vt

import (
	"strconv"
	"strings"
)

// applySGRRaw handles both standard semicolon SGR (`38;2;r;g;b`) and modern colon
// subparameter SGR (`4:3`, `4:0`, `38:2::r:g:b`, `58:2::r:g:b`) without falsely resetting.
func (t *Terminal) applySGRRaw(paramStr string) {
	if paramStr == "" {
		t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
		return
	}
	tokens := strings.Split(paramStr, ";")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.Contains(tok, ":") {
			subs := strings.Split(tok, ":")
			head, _ := strconv.Atoi(subs[0])
			switch head {
			case 4:
				style := 1
				if len(subs) > 1 {
					style, _ = strconv.Atoi(subs[1])
				}
				if style == 0 {
					t.attrs &^= AttrUnderline
				} else {
					t.attrs |= AttrUnderline
				}
			case 38, 48:
				isFG := head == 38
				if len(subs) >= 3 && subs[1] == "5" {
					idx, _ := strconv.Atoi(subs[2])
					c := Indexed(uint8(clamp(idx, 0, 255)))
					if isFG {
						t.fg = c
					} else {
						t.bg = c
					}
				} else if len(subs) >= 5 && subs[1] == "2" {
					// Support both 38:2:r:g:b (5 parts) and ITU T.416 38:2:cs:r:g:b (6 parts)
					off := 2
					if len(subs) >= 6 {
						off = 3
					}
					r, _ := strconv.Atoi(subs[off])
					g, _ := strconv.Atoi(subs[off+1])
					b, _ := strconv.Atoi(subs[off+2])
					c := RGB(uint8(clamp(r, 0, 255)), uint8(clamp(g, 0, 255)), uint8(clamp(b, 0, 255)))
					if isFG {
						t.fg = c
					} else {
						t.bg = c
					}
				}
			case 58:
				// Underline color — consume cleanly without resetting attributes.
			}
			continue
		}

		p := 0
		if tok != "" {
			p, _ = strconv.Atoi(tok)
		}
		switch {
		case p == 0:
			t.fg, t.bg, t.attrs = ColorDefault, ColorDefault, 0
		case p == 1:
			t.attrs |= AttrBold
		case p == 2:
			t.attrs |= AttrDim
		case p == 3:
			t.attrs |= AttrItalic
		case p == 4:
			t.attrs |= AttrUnderline
		case p == 7:
			t.attrs |= AttrReverse
		case p == 9:
			t.attrs |= AttrStrike
		case p == 22:
			t.attrs &^= AttrBold | AttrDim
		case p == 23:
			t.attrs &^= AttrItalic
		case p == 24:
			t.attrs &^= AttrUnderline
		case p == 27:
			t.attrs &^= AttrReverse
		case p == 29:
			t.attrs &^= AttrStrike
		case p >= 30 && p <= 37:
			t.fg = Indexed(uint8(p - 30))
		case p == 39:
			t.fg = ColorDefault
		case p >= 40 && p <= 47:
			t.bg = Indexed(uint8(p - 40))
		case p == 49:
			t.bg = ColorDefault
		case p >= 90 && p <= 97:
			t.fg = Indexed(uint8(p - 90 + 8))
		case p >= 100 && p <= 107:
			t.bg = Indexed(uint8(p - 100 + 8))
		case p == 38 || p == 48 || p == 58:
			isFG := p == 38
			isBG := p == 48
			if i+2 < len(tokens) && tokens[i+1] == "5" {
				idx, _ := strconv.Atoi(tokens[i+2])
				c := Indexed(uint8(clamp(idx, 0, 255)))
				if isFG {
					t.fg = c
				} else if isBG {
					t.bg = c
				}
				i += 2
			} else if i+4 < len(tokens) && tokens[i+1] == "2" {
				r, _ := strconv.Atoi(tokens[i+2])
				g, _ := strconv.Atoi(tokens[i+3])
				b, _ := strconv.Atoi(tokens[i+4])
				c := RGB(uint8(clamp(r, 0, 255)), uint8(clamp(g, 0, 255)), uint8(clamp(b, 0, 255)))
				if isFG {
					t.fg = c
				} else if isBG {
					t.bg = c
				}
				i += 4
			}
		case p == 59:
			// Default underline color
		}
	}
}
