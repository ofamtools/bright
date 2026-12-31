# Mabuchii's modal input as a library

**Yes, it can be a library, and the first part of it is one now.** Three packages have no import of Mabuchii any more, and a test keeps it so. The key decoder can follow as it is. The key bindings need one cut first.

Measured on the branch `feat/261226-modal-input-lib-editors`, based on v0.3.137.

## In short

| Package | What it does | Needs Mabuchii | State |
| --- | --- | --- | --- |
| `internal/modal` | Text of many lines with Vim keys | no | new |
| `internal/structdoc` | Structure of JSON, CSV, Markdown | no | new |
| `internal/textedit` | One input field, readline keys | no | cut loose |
| `internal/keymap`: keys | Bytes of a terminal to keys | no | needs its own package |
| `internal/keymap`: bindings | Keys to actions, `when` rules | yes | needs a cut |
| `internal/app` input | Decides who gets a key | yes | stays in Mabuchii |

**What I recommend:** let Mabuchii use the packages for two or three releases, then move them to a module of their own. The order is under "The way there".

## What there was

Mabuchii had modal input in four places, each with its own idea of a word, a motion and a copied text.

| Place | Lines | Has | Lacks |
| --- | --- | --- | --- |
| `textedit/buffer.go` | 696 in the package | readline, `h l w b e x D C`, undo | operators, visual, many lines |
| `app/copy_mode.go` | 986 | motions, visual, search over a pane | changes; it is read only |
| `app/motions.go` | 392 | rows and columns of a page | text |
| `keymap/` | 1,708 | decoding keys, chords, `when` | text |

**Three things tied them to Mabuchii:**

1. **`textedit` built the whole action catalog** to learn that ctrl+a goes to the start of a line. This was its only link, in `HandleReadline`.
2. **`keymap.Binding` is `catalog.DefaultBinding`**, and `when` rules read `domain.Facts` field by field (`factField`, `factBool` in `keymap.go`).
3. **Keys are dispatched by the app**, over its private state: overlay, side tabs, window prefix, reply box, attached pane. That is Mabuchii's own policy and not a library.

**Who uses what today** (files that are no tests): `keymap` 113, `textedit` 49. Most of the 113 are prototypes that only need the type `Key`.

## What is done

### `internal/modal`: an editor without a screen

- **Text:** lines, undo and redo as differences, a revision number for each state.
- **Vim:** counts, operators with motions and text objects, visual by character and by line, registers, marks, dot repeat, search, `:s` and ranges.
- **Typing:** the readline operations that Mabuchii has everywhere.
- **Keys are data:** `bindings.json`. A host adds rows, changes them, or takes them away.
- **No terminal, no colours, no clipboard, no files.** The host gets events for these.

```go
ed := modal.New(text, modal.Options{KeepIndent: true})

out := ed.Press(modal.Key{Name: "d"})  // a key in any mode
for _, e := range out.Events { }        // Yanked, Message, Write, Quit, Reload, Unknown
for _, k := range out.Unused { }        // keys that mean nothing here: the host uses them

ed.Edit(modal.Edit{Start: 4, End: 9, Text: "new"}) // a change from outside, one undo step
ed.Settle(height, margin, rowsOfLine)              // what is in view
ed.Line(i); ed.Cursor(); ed.Selection(); ed.Matches(i)
```

**Why `Unused` matters:** the editor does not have to know the keys of the program around it. In Mabuchii, `g f` still goes to Files from the middle of a file, although `g g` belongs to the editor.

### `internal/structdoc`: changes to a structure as changes to its text

- **JSON and JSON Lines:** nodes with their place in the text, paths, queries, set, rename, insert, remove, move, sort, format.
- **CSV and TSV:** cells, rows, columns. What is not changed keeps its quotes.
- **Markdown:** sections by heading, moving them, task boxes.

Each change is a list of `Splice{Start, End, Text}`. So a tree, a table and the text can share one undo, and a file keeps the way that it was typed.

### `internal/textedit`: cut loose

- The default keys are in `readline.json` beside the code.
- `HandleReadline` takes anything with `Pressed() (name string, char rune)`. `keymap.Key` has that method, so no caller changed.
- `TestReadlineKeysAreThoseOfBright` fails when the file and Mabuchii's catalog differ.

### The gate

`TestModalLibraryStandsAlone` fails when one of the three imports a package of Mabuchii.

## The way there

| Step | What | Size | Risk |
| --- | --- | --- | --- |
| 1 | Three packages stand alone | done | none known |
| 2 | Keys in their own package | small | many imports change |
| 3 | Bindings over an interface | medium | every key goes through it |
| 4 | Copy mode on `modal` | medium | keys must stay the same |
| 5 | One set of registers | small | wait for the registers lane |
| 6 | A module of its own | small | versions to keep in step |

**Step 2, keys.** `key.go`, `parse.go`, `paste.go` and `protocol.go` (1,232 lines) import nothing of Mabuchii. Move them to `internal/keys`, and leave `type Key = keys.Key` in `keymap`, so that nothing else has to change at once.

**Step 3, bindings.** Give the resolver a type of its own and let it ask for facts by name:

```go
package bind

type Row struct {
	Mode, Keys, When, Action string
	Args                     map[string]any
	Priority                 int
}

// Facts answers what a when rule asks for, such as page, focusedKind or a name of a page.
type Facts interface{ Fact(name string) (value string, ok bool) }

func New(rows []Row) *Resolver
func (r *Resolver) Feed(key string, f Facts) Match // Action and Args, or Pending
```

Mabuchii then turns its records into rows and gives `domain.Facts` one method. The rule about modes that share keys (`modeMatches`) becomes a parameter.

**Step 4, copy mode.** Open `modal.New(history)` with the rows for changes taken away. This removes the second set of motions and the second search from `copy_mode.go`. What stays is drawing with the colours of the pane, and following the pane while it is live. Before the change, write down each key of copy mode in a test, because a few differ from Vim.

**Step 5, registers.** The lane "Input prefixes & registers" adds `RegisterBank` with texts, records, files and attachments. The library should only know texts. `Yanked` already names the register, so Mabuchii can put the text into its own bank, and `Editor.Put` can take from it.

**Step 6, the module.** `modal`, `structdoc`, `textedit`, `keys` and `bind` in one repository, each usable alone. They need only the standard library. Do it when a second program wants them. o-json is the likely one: it has its own Vim editing for raw text.

## Rules for the public API

- **No exported fields on anything with state.** Plain values such as `Pos`, `Key`, `Edit` and `Event` have them.
- **The library never does something outside.** It returns events.
- **A key is a name.** `ctrl+a`, `enter`, `d`. How a terminal sends it is for `keys`.
- **Defaults are data** that a host can list: `DefaultBindings()` and `Commands()`.
- **A call never fails.** Text from outside is taken as it is, and a wrong place is moved to the nearest one that exists.

## What came from o-json

| Idea in o-json | In Mabuchii's editor |
| --- | --- |
| Tree with fold and types | yes, `enter`, `space`, `E` |
| Paths from the root, `orders[].id` | the same way to write them |
| Copy path, copy value | `Y` and `y` |
| Table over a list of objects | `tab` |
| Filter on one field | `f`, as `orders[state=open]` |
| Raw text with Vim keys | `tab` until text |
| Pretty and minified | `=` and `-` |
| Broken text never blocks | the same, with the line where it stops |
| Save beside, then rename | the same, and links and mode stay |
| One undo for all | the same |
| Merged shape of all rows | not taken |
| Pipeline of steps, jq, flatten | not taken |
| JSON inside strings or text | not taken |

**Why the last three are not in:** they look at data and make new data from it. The editor changes a file. o-json does the first well already, and a file can be opened there.

## What I am not sure about

- **Very large files.** The editor takes up to 8 MB. Each change parses a JSON or CSV file again; that is fine for normal files and was not measured near the limit.
- **Text of one input field.** `textedit` and `modal` both know readline. They could become one, but `textedit` wraps lines in its own way for input boxes. I would only try it after step 4.
- **Wide characters that are joined**, such as flags and families, count as several. The same is true for Mabuchii's input fields today.
