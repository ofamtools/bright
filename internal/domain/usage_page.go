package domain

const (
	// UsageDashboardPageSetting shows the Provider Usage web dashboard page in navigation,
	// page picker, and page pins.
	UsageDashboardPageSetting = "ui.usage_dashboard_page"

	// UsageRefreshIntervalSetting configures how often the background daemon refreshes
	// cached provider_usage records in minutes (0 disables background auto-refresh).
	UsageRefreshIntervalSetting = "usage.refresh_interval_minutes"
)
