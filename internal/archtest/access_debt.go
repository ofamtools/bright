package archtest

import (
	_ "embed"

	oarch "ofam.dev/o-archtest"
)

//go:embed access_debt.json
var accessDebtJSON []byte

// AccessDebt lists, per struct, how many direct uses of its private fields from
// outside its own methods existed when the gate began to see them. It may only shrink.
func AccessDebt() (map[string]int, error) {
	return oarch.LoadAccessDebt(accessDebtJSON)
}

// ApplyAccessDebt drops the violations of each struct with recorded debt up to its cap.
func ApplyAccessDebt(found []EncapsulationViolation, debt map[string]int) (kept []EncapsulationViolation, stale []string) {
	return oarch.ApplyAccessDebt(found, debt, "internal/archtest/access_debt.json")
}
