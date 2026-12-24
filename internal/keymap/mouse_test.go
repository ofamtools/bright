package keymap

import (
	"bytes"
	"testing"
)

func TestDecodeSGRMouseButtonsReleasesAndModifiers(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		kName string
		kind  MouseKind
		btn   int
		x, y  int
		shift bool
		alt   bool
		ctrl  bool
	}{
		{
			name: "left press", raw: "\x1b[<0;12;5M",
			kName: "mouse:left", kind: MousePress, btn: 0, x: 11, y: 4,
		},
		{
			name: "middle press", raw: "\x1b[<1;12;5M",
			kName: "mouse:middle", kind: MousePress, btn: 1, x: 11, y: 4,
		},
		{
			name: "right press", raw: "\x1b[<2;12;5M",
			kName: "mouse:right", kind: MousePress, btn: 2, x: 11, y: 4,
		},
		{
			name: "left release", raw: "\x1b[<0;12;5m",
			kName: "mouse:release", kind: MouseRelease, btn: 0, x: 11, y: 4,
		},
		{
			name: "middle release", raw: "\x1b[<1;12;5m",
			kName: "mouse:release", kind: MouseRelease, btn: 1, x: 11, y: 4,
		},
		{
			name: "right release", raw: "\x1b[<2;12;5m",
			kName: "mouse:release", kind: MouseRelease, btn: 2, x: 11, y: 4,
		},
		{
			name: "shift left press", raw: "\x1b[<4;12;5M",
			kName: "mouse:left", kind: MousePress, btn: 0, x: 11, y: 4, shift: true,
		},
		{
			name: "alt middle press", raw: "\x1b[<9;12;5M",
			kName: "mouse:middle", kind: MousePress, btn: 1, x: 11, y: 4, alt: true,
		},
		{
			name: "ctrl right press", raw: "\x1b[<18;12;5M",
			kName: "mouse:right", kind: MousePress, btn: 2, x: 11, y: 4, ctrl: true,
		},
		{
			name: "shift+alt+ctrl left press", raw: "\x1b[<28;12;5M",
			kName: "mouse:left", kind: MousePress, btn: 0, x: 11, y: 4, shift: true, alt: true, ctrl: true,
		},
		{
			name: "top-left 1;1 clamps to 0;0", raw: "\x1b[<0;1;1M",
			kName: "mouse:left", kind: MousePress, btn: 0, x: 0, y: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keys := DecodeKeys([]byte(tc.raw))
			if len(keys) != 1 {
				t.Fatalf("DecodeKeys(%q) returned %d keys (%+v), want 1", tc.raw, len(keys), keys)
			}
			k := keys[0]
			if !k.IsMouse() {
				t.Fatalf("expected IsMouse()=true, got %+v", k)
			}
			if k.Name != tc.kName {
				t.Errorf("Name = %q, want %q", k.Name, tc.kName)
			}
			if !bytes.Equal(k.Raw, []byte(tc.raw)) {
				t.Errorf("Raw = %q, want %q", k.Raw, tc.raw)
			}
			ev := k.Mouse
			if ev.Kind != tc.kind || ev.Button != tc.btn || ev.X != tc.x || ev.Y != tc.y ||
				ev.Shift != tc.shift || ev.Alt != tc.alt || ev.Ctrl != tc.ctrl {
				t.Errorf("Mouse = %+v, want Kind=%v Btn=%d (%d,%d) Shift=%v Alt=%v Ctrl=%v",
					ev, tc.kind, tc.btn, tc.x, tc.y, tc.shift, tc.alt, tc.ctrl)
			}
		})
	}
}

func TestDecodeSGRMouseWheel(t *testing.T) {
	up := DecodeKeys([]byte("\x1b[<64;30;15M"))
	if len(up) != 1 || !up[0].IsMouse() {
		t.Fatalf("wheel up decode failed: %+v", up)
	}
	if up[0].Name != "mouse:wheel_up" || up[0].Mouse.Kind != MouseWheelUp || up[0].Mouse.X != 29 || up[0].Mouse.Y != 14 {
		t.Fatalf("unexpected wheel up event: %+v", up[0])
	}

	down := DecodeKeys([]byte("\x1b[<65;30;15M"))
	if len(down) != 1 || !down[0].IsMouse() {
		t.Fatalf("wheel down decode failed: %+v", down)
	}
	if down[0].Name != "mouse:wheel_down" || down[0].Mouse.Kind != MouseWheelDown || down[0].Mouse.X != 29 || down[0].Mouse.Y != 14 {
		t.Fatalf("unexpected wheel down event: %+v", down[0])
	}

	// Verify constructors match SGR decoding.
	click := MouseClick(11, 4)
	if !click.IsMouse() || click.Mouse.Kind != MousePress || click.Mouse.Button != 0 || click.Mouse.X != 11 || click.Mouse.Y != 4 {
		t.Fatalf("MouseClick(11,4) = %+v", click)
	}
	wUp := MouseWheel(29, 14, true)
	if !wUp.IsMouse() || wUp.Mouse.Kind != MouseWheelUp || wUp.Mouse.X != 29 || wUp.Mouse.Y != 14 {
		t.Fatalf("MouseWheel up = %+v", wUp)
	}
	wDn := MouseWheel(29, 14, false)
	if !wDn.IsMouse() || wDn.Mouse.Kind != MouseWheelDown || wDn.Mouse.X != 29 || wDn.Mouse.Y != 14 {
		t.Fatalf("MouseWheel down = %+v", wDn)
	}
}

func TestDecodeLegacyX10MouseNoPayloadLeak(t *testing.T) {
	// ESC [ M Cb Cx Cy where Cb=32+0 (left press), Cx=33+11 (col 11), Cy=33+4 (row 4), followed by 'x'.
	buf := []byte{0x1b, '[', 'M', 32 + 0, 33 + 11, 33 + 4, 'x'}
	keys := DecodeKeys(buf)
	if len(keys) != 2 {
		t.Fatalf("DecodeKeys(X10+'x') returned %d keys (%+v), want 2 (no stray payload bytes)", len(keys), keys)
	}
	if !keys[0].IsMouse() || keys[0].Name != "mouse:left" || keys[0].Mouse.Kind != MousePress ||
		keys[0].Mouse.Button != 0 || keys[0].Mouse.X != 11 || keys[0].Mouse.Y != 4 {
		t.Fatalf("X10 press = %+v", keys[0])
	}
	if keys[1].IsMouse() || keys[1].Name != "x" || keys[1].Rune != 'x' {
		t.Fatalf("trailing key = %+v, want 'x'", keys[1])
	}

	// X10 release (btn=3) + wheel up (64) + wheel down (65).
	rel := DecodeKeys([]byte{0x1b, '[', 'M', 32 + 3, 33 + 5, 33 + 2})
	if len(rel) != 1 || rel[0].Mouse.Kind != MouseRelease || rel[0].Mouse.X != 5 || rel[0].Mouse.Y != 2 {
		t.Fatalf("X10 release = %+v", rel)
	}
	wUp := DecodeKeys([]byte{0x1b, '[', 'M', 32 + 64, 33 + 5, 33 + 2})
	if len(wUp) != 1 || wUp[0].Mouse.Kind != MouseWheelUp {
		t.Fatalf("X10 wheel up = %+v", wUp)
	}
	wDn := DecodeKeys([]byte{0x1b, '[', 'M', 32 + 65, 33 + 5, 33 + 2})
	if len(wDn) != 1 || wDn[0].Mouse.Kind != MouseWheelDown {
		t.Fatalf("X10 wheel down = %+v", wDn)
	}

	// Truncated X10 sequence must not leak Cb/Cx bytes as stray printable keys.
	trunc := DecodeKeys([]byte{0x1b, '[', 'M', 32, 44})
	if len(trunc) != 0 {
		t.Fatalf("truncated X10 leaked keys: %+v", trunc)
	}
}

func TestDecodeKeysMixedKeyAndSGRMouseBuffer(t *testing.T) {
	buf := []byte("j\x1b[<0;12;5M\x1b[<0;12;5m\x1b[<64;8;3Mk")
	keys := DecodeKeys(buf)
	if len(keys) != 5 {
		t.Fatalf("got %d keys (%+v), want 5", len(keys), keys)
	}
	if keys[0].IsMouse() || keys[0].Name != "j" || keys[0].Rune != 'j' {
		t.Fatalf("keys[0] = %+v, want 'j'", keys[0])
	}
	if !keys[1].IsMouse() || keys[1].Name != "mouse:left" || keys[1].Mouse.X != 11 || keys[1].Mouse.Y != 4 {
		t.Fatalf("keys[1] = %+v, want mouse:left (11,4)", keys[1])
	}
	if !keys[2].IsMouse() || keys[2].Name != "mouse:release" || keys[2].Mouse.X != 11 || keys[2].Mouse.Y != 4 {
		t.Fatalf("keys[2] = %+v, want mouse:release (11,4)", keys[2])
	}
	if !keys[3].IsMouse() || keys[3].Name != "mouse:wheel_up" || keys[3].Mouse.X != 7 || keys[3].Mouse.Y != 2 {
		t.Fatalf("keys[3] = %+v, want mouse:wheel_up (7,2)", keys[3])
	}
	if keys[4].IsMouse() || keys[4].Name != "k" || keys[4].Rune != 'k' {
		t.Fatalf("keys[4] = %+v, want 'k'", keys[4])
	}
}
