package domain

// A noun says in OpensOnProp where enter takes its records: the id of a page, "custom:" and
// the id of a custom page, or one of the three words below.
const (
	OpensOnProp = "opensOn"

	HomeShow   = "show"   // the record page of the record itself
	HomeSelf   = "self"   // the record is a page: open that page
	HomeSource = "source" // the record is about another record: go to that one

	HomeCustomPrefix = "custom:"

	// EnterOpensHomeSetting off restores the way before OpensOnProp: a pane, turn, question
	// and task had a fixed page, and every other record opened as itself.
	EnterOpensHomeSetting = "ui.enter_opens_home"
)

// OpensOn is where enter takes the records of this noun, HomeShow when the noun does not say.
func (r Record) OpensOn() string {
	if v := r.StringProp(OpensOnProp); v != "" {
		return v
	}
	return HomeShow
}

const (
	// ActionResultsSetting opens the Result page for an action that is run for its answer.
	ActionResultsSetting = "ui.action_results"
	// ResultPage is the name of that page.
	ResultPage = "result"
	// SchedulesShowServicesSetting shows running background services on the Schedules page.
	// Off by default because running services live on their triggering pane's Panes page.
	SchedulesShowServicesSetting = "ui.schedules_show_services"
)
