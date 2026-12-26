package domain

import "fmt"

// NotBuilt is the answer of something that has its name and its place, and no work behind it yet.
func NotBuilt(what string) error { return fmt.Errorf("%s is not built yet", what) }
