package dispatch

import "strings"

// printed tells what a program printed. Rows or JSON are an answer, one line fits in the message.
func printed(res Result, data map[string]any) Result {
	text, _ := data["stdout"].(string)
	text = strings.TrimSpace(text)
	switch data["json"].(type) {
	case map[string]any, []any:
		res.Data = data
		return res
	}
	if strings.Contains(text, "\n") {
		res.Data = data
		return res
	}
	if res.Done = data; text != "" {
		res.Message += ": " + text
	}
	return res
}
