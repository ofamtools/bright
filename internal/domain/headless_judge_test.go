package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestAProgramIsAskedAsItsRecordSays(t *testing.T) {
	got, err := BuildHeadlessJudgeCommand(`-p {prompt} {model} --rules {system} --tools ""`, "--model {model}", "small one", "Be brief.", "a; b")
	if want := []string{"-p", "a; b", "--model", "small one", "--rules", "Be brief.", "--tools", ""}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q (%v)", got, err)
	}
	got, err = BuildHeadlessJudgeCommand("exec {model} {prompt}", "", "default", "Be brief.", "Hi")
	if want := []string{"exec", "Be brief.\n\nHi"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("without a model and a place for the rules: %q (%v)", got, err)
	}
	if _, err := BuildHeadlessJudgeCommand("exec {model} {prompt}", "", "small", "", "Hi"); err == nil {
		t.Error("a model that cannot be given is left out without a word")
	}
	if got := WithoutModel([]string{"--model", "a", "-m=b", "--fallback-model", "c", "-c", "model=d", "-c", "x=1", "--", "-m"}); strings.Join(got, " ") != "--fallback-model c -c x=1 -- -m" {
		t.Errorf("without its model: %q", got)
	}
}

func TestPlainAnswerOfEachProgram(t *testing.T) {
	for output, want := range map[string]string{
		`{"result":"fine","is_error":false}`: `{"result":"fine","is_error":false}`,
		"fine\n":                             `{"result":"fine"}`,
		`{"response":"fine","stats":{}}`:     `{"result":"fine"}`,
		`{"new":[],"exchanges":[]}`:          `{"result":"{\"new\":[],\"exchanges\":[]}"}`,
		"":                                   "",
		`{"error":{"message":"no money"}}`:   `{"is_error":true,"result":"{\"error\":{\"message\":\"no money\"}}"}`,
		`{"type":"thread.started","thread_id":"x"}
{"type":"item.completed","item":{"type":"reasoning","text":"Hm."}}
{"type":"item.completed","item":{"type":"agent_message","text":"fine"}}
{"type":"turn.completed","usage":{"input_tokens":3}}`: `{"result":"fine","usage":{"input_tokens":3}}`,
	} {
		if got := PlainAnswer(output); got != want {
			t.Errorf("%s: %s", output, got)
		}
	}
}
