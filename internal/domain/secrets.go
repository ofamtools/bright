package domain

import "regexp"

type secretFormat struct {
	name string
	form *regexp.Regexp
}

// secretFormats are formats that nothing else has. A word like "password" is no proof.
var secretFormats = []secretFormat{
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----(?s:.*?-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|.*)`)},
	{"an Anthropic key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	{"a payment key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{16,}`)},
	{"an OpenAI key", regexp.MustCompile(`\bsk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{32,}`)},
	{"a GitHub token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})`)},
	{"a GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{"an AWS key", regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|(?i:aws_secret_access_key)["']?\s*[=:]\s*["']?[A-Za-z0-9/+]{40}`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{20,}|https://hooks\.slack\.com/services/[A-Za-z0-9/]{20,}`)},
	{"a Google key", regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`)},
	{"an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`)},
	{"a Hugging Face token", regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`)},
	{"a login token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
}

var (
	placeholder = regexp.MustCompile(`(?i)example|x{6}|placeholder|your[-_]|\.\.\.|0{8}|1234567`)
	// perhapsSecret is too vague to hold a message, but nobody outside needs to see it.
	perhapsSecret = regexp.MustCompile(`(?i)\b[\w-]*(?:password|passwd|passphrase|secret|token|api[-_]?key)["']?\s*(?:[=:]|\bis\b)\s*["']?[^\s"']{6,}|://[^\s/:@]+:[^\s/@]+@|\b[A-Za-z0-9+/_-]{32,}={0,2}`)
)

// SecretIn names the first secret in a text, or is empty. The value itself is never in the name.
func SecretIn(text string) string {
	for _, f := range secretFormats {
		for _, found := range f.form.FindAllString(text, -1) {
			if !placeholder.MatchString(found) {
				return f.name
			}
		}
	}
	return ""
}

// HideSecrets replaces every secret in a known format, for a screen.
func HideSecrets(text string) string {
	for _, f := range secretFormats {
		text = f.form.ReplaceAllLiteralString(text, "[hidden: "+f.name+"]")
	}
	return text
}

// HideLikelySecrets also hides what only may be a secret.
func HideLikelySecrets(text string) string {
	return perhapsSecret.ReplaceAllLiteralString(HideSecrets(text), "[hidden]")
}
