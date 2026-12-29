package page

import "ofam.dev/mabuchii/internal/domain"

// OffLimits is the list of what must not be started on this machine, with what the loaded
// records say about programs and models.
func OffLimits(s Snapshot) domain.OffLimits {
	if s == nil {
		return domain.OffLimits{}
	}
	list := ""
	for rec := range s.Records("setting") {
		if rec.ID == domain.OffLimitsSetting {
			list = domain.FormatValue(rec.Props["value"])
		}
	}
	var programs, profiles []domain.Record
	for rec := range s.Records("harness") {
		programs = append(programs, rec)
	}
	for rec := range s.Records("profile") {
		profiles = append(profiles, rec)
	}
	return domain.NewOffLimits(list, programs, profiles)
}
