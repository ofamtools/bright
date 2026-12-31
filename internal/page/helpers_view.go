package page

import "ofam.dev/mabuchii/internal/domain"

// ShowHelpers hands over the AI calls that Mabuchii makes by itself. Open is the one that the page
// has open, with its texts, or without a number.
type ShowHelpers struct {
	View domain.AIOverview
	Open domain.AICall
	Err  error
}

func (ShowHelpers) intent() {}
