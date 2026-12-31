package talk

// Kept is where the owner reads, for the next run of Mabuchii. Without a turn it is the newest.
type Kept struct {
	Turn string `json:"turn,omitempty"`
	Down int    `json:"down,omitempty"`
}

func (r *Reader) Keep() Kept { return Kept{r.turnID, r.scroll} }

// Return goes to a kept place. The next Settle brings it into range.
func (r *Reader) Return(to Kept) { r.turnID, r.scroll, r.seek = to.Turn, max(0, to.Down), false }

func (st *Stack) Keep() Kept { return Kept{st.turnID, st.down} }

// Return goes to a kept place. The next Settle brings it into range.
func (st *Stack) Return(to Kept) {
	st.turnID, st.down, st.seek, st.placed = to.Turn, max(0, to.Down), false, to.Down <= 0
}
