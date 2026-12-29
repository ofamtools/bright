package keymap

import okey "ofam.dev/o-tui/key"

const (
	KeyboardProtocolEnable  = okey.KeyboardProtocolEnable
	KeyboardProtocolDisable = okey.KeyboardProtocolDisable
	PasteText               = okey.PasteText

	MouseNone      = okey.MouseNone
	MousePress     = okey.MousePress
	MouseRelease   = okey.MouseRelease
	MouseWheelUp   = okey.MouseWheelUp
	MouseWheelDown = okey.MouseWheelDown
)

type (
	Key        = okey.Key
	Decoder    = okey.Decoder
	MouseEvent = okey.MouseEvent
	MouseKind  = okey.MouseKind
	Protocol   = okey.Protocol
)

func DecodeKeys(buf []byte) []Key        { return okey.DecodeKeys(buf) }
func MouseClick(x, y int) Key            { return okey.MouseClick(x, y) }
func MouseWheel(x, y int, up bool) Key   { return okey.MouseWheel(x, y, up) }
func ParseKey(token string) (Key, error) { return okey.ParseKey(token) }

// Typed is the key as typed text sees it: shift+space is a space, also when no letter came with it.
func Typed(k Key) Key {
	if k.Rune == 0 && k.Name == "shift+space" {
		k.Rune = ' '
	}
	return k
}

func ParseKeySequence(tokens []string, text string) ([]Key, error) {
	return okey.ParseKeySequence(tokens, text)
}
