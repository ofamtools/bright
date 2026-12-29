package app

import (
	"ofam.dev/mabuchii/internal/page/confirm"
)

// askPullApproval opens the question before an approval goes to GitHub. "Not now" is chosen
// first, and yes has no key of its own.
func (a *App) askPullApproval(id string) error {
	plan, err := a.dispatcher.PlanPullApproval(a.ctxBG(), id)
	if err != nil {
		return err
	}
	as := "It is sent with the account that gh uses now."
	if plan.Account != "" {
		as = "It is sent as " + plan.Account + "."
	}
	a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{
		Title: "Approve this pull request?", Badge: "OTHERS SEE IT",
		TargetIcon: "⑂", TargetColor: "amber", TargetLabel: plan.Repo + " #" + plan.Number, TargetMeta: plan.Title,
		Body:         "This sends an approval to GitHub. Others see it at once, and Mabuchii cannot take it back. " + as,
		ConfirmLabel: "Send the Approval", CancelLabel: "Not Now", ByChoice: true,
	}), func(answer any) {
		if _, yes := answer.(confirm.Accepted); !yes {
			a.ui.setStatus("Nothing was sent", false)
			return
		}
		if !a.queue.byUser() { // keys that an agent sent
			a.ui.setStatus("Nothing was sent: only you can say yes to this", true)
			return
		}
		wait, err := a.dispatcher.SendPullApproval(a.ctxBG(), plan.ID)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.ui.setStatus("Sending the approval of "+plan.Repo+" #"+plan.Number+" to GitHub…", false)
		go func() { // GitHub can take seconds; the result comes to the status line of any page
			res, err := wait()
			a.calls.hand(func() {
				if err != nil {
					a.ui.setStatus(err.Error(), true)
					return
				}
				a.ui.setStatus(res.Message, false)
				a.refreshCacheIfNeeded()
			}, a.markDirty)
		}()
	})
	return nil
}
