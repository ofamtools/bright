package store

import "maps"

// allSettings is every seeded setting.
func allSettings() map[string]map[string]any {
	all := defaultSettings()
	maps.Copy(all, historySettings())
	maps.Copy(all, projectColorSettings())
	maps.Copy(all, pageTabSettings())
	maps.Copy(all, pageOrderSettings())
	maps.Copy(all, decisionNewsSettings())
	maps.Copy(all, updateSettings())
	maps.Copy(all, recordTimeSettings())
	maps.Copy(all, offLimitsSettings())
	maps.Copy(all, settingsInFiles())
	describeSettingValues(all)
	return all
}
