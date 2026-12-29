package domain

import "ofam.dev/o-agentkit/secrets"

// SecretIn names the first secret in a text, or is empty.
func SecretIn(text string) string { return secrets.SecretIn(text) }

// HideSecrets replaces every secret in a known format, for a screen.
func HideSecrets(text string) string { return secrets.HideSecrets(text) }

// HideLikelySecrets also hides what only may be a secret.
func HideLikelySecrets(text string) string { return secrets.HideLikelySecrets(text) }
