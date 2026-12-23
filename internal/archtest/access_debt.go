package archtest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

//go:embed access_debt.json
var accessDebtJSON []byte

// AccessDebt lists, per struct, how many direct uses of its private fields from
// outside its own methods existed when the gate began to see them. It may only shrink.
func AccessDebt() (map[string]int, error) {
	debt := map[string]int{}
	err := json.Unmarshal(accessDebtJSON, &debt)
	return debt, err
}

// ApplyAccessDebt drops the violations of each struct with recorded debt. A count above
// the debt becomes one violation, since listing every old use would bury the new one. A
// count below it is reported as stale, so a fix lowers the limit for good.
func ApplyAccessDebt(found []EncapsulationViolation, debt map[string]int) (kept []EncapsulationViolation, stale []string) {
	count := map[string]int{}
	for _, v := range found {
		count[v.Struct]++
	}
	for _, v := range found {
		if debt[v.Struct] == 0 {
			kept = append(kept, v)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(debt)) {
		n := count[name]
		if n > debt[name] {
			kept = append(kept, EncapsulationViolation{
				File: "internal/archtest/access_debt.json", Line: 1, Rule: "access_debt", Struct: name,
				Message: fmt.Sprintf("NEW DIRECT ACCESS: %s has %d uses of its private fields from outside its methods, %d allowed; use a method for the ones your diff adds", name, n, debt[name]),
			})
		}
		if n < debt[name] {
			stale = append(stale, fmt.Sprintf("ACCESS DEBT PAID: %s is down to %d direct uses from %d; set it to %d in internal/archtest/access_debt.json (remove it at 0)", name, n, debt[name], n))
		}
	}
	return kept, stale
}
