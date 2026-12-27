package modal

import (
	"strconv"
	"strings"
)

// prefix is what was typed of a command that is not complete, such as "a2d3.
type prefix struct {
	count    int
	opCount  int
	operator string
	opKeys   string
	keys     []Key
	wait     string // the command that waits for a character
	register rune
}

func (p *prefix) String() string {
	var b strings.Builder
	if p.register != 0 {
		b.WriteString(`"` + string(p.register))
	}
	if p.opCount > 0 {
		b.WriteString(strconv.Itoa(p.opCount))
	}
	b.WriteString(strings.ReplaceAll(p.opKeys, " ", ""))
	if p.count > 0 {
		b.WriteString(strconv.Itoa(p.count))
	}
	for _, k := range p.keys {
		b.WriteString(k.Name)
	}
	return b.String()
}

func (p *prefix) clear() { *p = prefix{} }

// fresh is whether nothing of a command was typed yet. An operator can wait for its motion.
func (p *prefix) fresh() bool { return p.count == 0 && p.register == 0 && len(p.keys) == 0 }

func (p *prefix) empty() bool {
	return p.fresh() && p.opCount == 0 && p.operator == "" && p.wait == ""
}

// digit takes a digit of a count. A 0 without one before it is a command.
func (p *prefix) digit(name string) bool {
	if len(p.keys) > 0 || len(name) != 1 || name[0] < '0' || name[0] > '9' || name == "0" && p.count == 0 {
		return false
	}
	p.count = min(p.count*10+int(name[0]-'0'), 999999)
	return true
}

// add takes a key and gives all keys of the command so far.
func (p *prefix) add(k Key) string {
	p.keys = append(p.keys, k)
	return joinKeys(p.keys)
}

func (p *prefix) typed() []Key { return p.keys }

func (p *prefix) waitFor(command string) { p.wait = command }

// waited is the command that waits for the next character. It waits only once.
func (p *prefix) waited() string {
	command := p.wait
	p.wait = ""
	return command
}

func (p *prefix) into() rune { return p.register }

func (p *prefix) choose(register rune) {
	p.register, p.keys = register, nil
}

func (p *prefix) waiting() string { return p.operator }

// operate waits for what the operator works on. Its count comes before that of the motion.
func (p *prefix) operate(operator string) {
	p.operator, p.opKeys, p.keys = operator, joinKeys(p.keys), nil
	p.opCount, p.count = p.count, 0
}

// twice is whether the keys are the operator again, as in d d. Of g u, one u is enough.
func (p *prefix) twice(keys string) bool {
	return p.opKeys != "" && (keys == p.opKeys || keys == p.opKeys[strings.LastIndex(p.opKeys, " ")+1:])
}

func (p *prefix) ask(char rune) ask {
	return ask{
		count: max(1, p.count) * max(1, p.opCount), hasCount: p.count > 0 || p.opCount > 0,
		char: char, pending: p.operator != "",
	}
}

func joinKeys(keys []Key) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Name
	}
	return strings.Join(names, " ")
}
