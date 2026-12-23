package app

// Held in place by locked internal/archtest/encapsulation_contract_test.go;
// the record form and dropdown live in internal/page/form.
type recordForm struct {
	_ struct{}
}

type formDropdown struct {
	_ struct{}
}
