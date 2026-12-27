// Package modal is a Vim-style text editor without a screen: text, cursor, modes, operators,
// registers and undo. It knows nothing of Bright and imports only the standard library, so it
// can be moved to a module of its own and used by any program.
//
// The host turns what its terminal sends into Keys and calls Press. The Outcome says what the
// host has to do (Events) and which keys the editor has no use for (Unused), so that the host
// can use those itself. To draw, the host reads Line, Cursor, Selection and Matches.
//
//	ed := modal.New("hello world\n", modal.Options{})
//	for _, name := range []string{"d", "w"} {
//		ed.Press(modal.Key{Name: name})
//	}
//	ed.Text() // "world\n"
//
// Keys are data: DefaultBindings lists all of them, Commands says what each command does, and
// Options.Bindings adds to them or changes them.
package modal
