package catalog

import "slices"

// groupedActions are the actions that live in a file of their own, one line for each group so
// that two features that add one do not clash.
func groupedActions() []ActionSpec {
	return slices.Concat(
		gitActions(),
		messageActions(),
		checklistActions(),
		coordinationActions(),
		commitActions(),
		changedFileActions(),
		changeActions(),
		decisionActions(),
		byPaneActions(),
		pullActions(),
		turnReplyActions(),
		turnSummaryActions(),
		nounsActions(),
		topicActions(),
		viewActions(),
		pageTabActions(),
		sideTabActions(),
		pageOrderActions(),
		systemActions(),
		helperActions(),
		releasesPageActions(),
		offLimitsActions(),
		finderActions(),
		queueActions(),
		releaseActions(),
		branchActions(),
		fileActions(),
		attachmentActions(),
		pipelineFileActions(),
		recordTimeActions(),
		checkInActions(),
		coordinationTurnActions(),
		laneArchiveActions(),
		fileChangeActions(),
		fileEditActions(),
		todayViewActions(),
		taskListActions(),
		taskMoveActions(),
		bindingGapActions(),
		tagsActions(),
		registerActions(),
		connectorActions(),
		activePaneActions(),
		queryActions(),
	)
}
