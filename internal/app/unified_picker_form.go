package app

import (
	"bright/internal/domain"
	"bright/internal/page/picker"
	"bright/internal/page/picker/flow"
)

// pickerFlowHost lends the pickers the record forms of this window.
func (a *App) pickerFlowHost() flow.Host {
	return flow.Host{
		On: a.ui.settingBool, Schemas: a.ui.cachedSchemas, Get: a.store.Get, Reload: a.reloadCache,
		Row:  func(rec domain.Record) picker.Item { return a.ui.createdPickerItem(rec, false) },
		Form: a.createFormWith, Edit: a.openRecordFormDialog, Next: a.hosted.nextForm(),
	}
}
