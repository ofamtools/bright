// Package parse parses Markdown documents into typed block components and inline spans.
package parse

// BlockKind identifies a parsed Markdown block component.
type BlockKind int

const (
	KindBlank BlockKind = iota
	KindHeading
	KindTable
	KindCodeBlock
	KindCallout
	KindBlockquote
	KindChecklist
	KindList
	KindDivider
	KindFileBlock
	KindXMLBlock
	KindParagraph
)

// Align is the horizontal alignment of a Markdown table column.
type Align int

const (
	AlignLeft Align = iota
	AlignCenter
	AlignRight
)

// Span is a styled run of text on a line: "", "bold", "italic", "code", "link", or a tone name.
type Span struct {
	Text, Look, URI string
}

// Block is one typed Markdown block component.
type Block interface{ Kind() BlockKind }

type Blank struct{}
type Divider struct{}
type FileBlock struct{ Raw string }
type XMLBlock struct {
	Tag    string
	Attrs  string
	Blocks []Block
}
type Paragraph struct{ Lines []string }
type Blockquote struct{ Lines []string }
type CodeBlock struct {
	Lang  string
	Lines []string
}
type Heading struct {
	Level int
	Text  string
	Spans []Span
}
type Table struct {
	Headers   [][]Span
	Aligns    []Align
	Rows      [][][]Span
	HasHeader bool
}
type Callout struct {
	CalloutKind, Title string
	Lines              []string
}
type ChecklistItem struct {
	Checked bool
	LineIdx int
	Indent  int
	Text    string
	Spans   []Span
}
type Checklist struct{ Items []ChecklistItem }
type ListItem struct {
	Ordered bool
	Number  int
	Indent  int
	Text    string
	Spans   []Span
}
type List struct {
	Ordered bool
	Items   []ListItem
}

func (Blank) Kind() BlockKind      { return KindBlank }
func (Heading) Kind() BlockKind    { return KindHeading }
func (Table) Kind() BlockKind      { return KindTable }
func (CodeBlock) Kind() BlockKind  { return KindCodeBlock }
func (Callout) Kind() BlockKind    { return KindCallout }
func (Blockquote) Kind() BlockKind { return KindBlockquote }
func (Checklist) Kind() BlockKind  { return KindChecklist }
func (List) Kind() BlockKind       { return KindList }
func (Divider) Kind() BlockKind    { return KindDivider }
func (FileBlock) Kind() BlockKind  { return KindFileBlock }
func (XMLBlock) Kind() BlockKind   { return KindXMLBlock }
func (Paragraph) Kind() BlockKind  { return KindParagraph }
