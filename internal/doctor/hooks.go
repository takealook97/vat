package doctor

import (
	"context"

	"github.com/takealook97/vat/internal/gitx"
	"github.com/takealook97/vat/internal/hooks"
	"github.com/takealook97/vat/internal/workspace"
)

const sectionHooks = "hooks"

// checkHooks reports `vat hooks check`'s findings, and nothing at all for a
// clone that never opted in: doctor's output there must not change, because
// scripts read it.
func checkHooks(ctx context.Context, ws *workspace.Workspace) []Finding {
	if !gitx.IsRepository(ws.Root) {
		return nil
	}
	report, err := hooks.Check(ctx, hooks.ForWorkspace(ws))
	if err != nil || !report.OptedIn {
		return nil
	}
	findings := make([]Finding, 0, len(report.Items))
	for _, item := range report.Items {
		status := StatusOK
		fix := ""
		if item.Level == hooks.LevelWarn {
			status, fix = StatusWarn, "vat hooks install"
		}
		findings = append(findings, Finding{
			Section: sectionHooks, Subject: item.Repository + " " + item.Subject,
			Status: status, Detail: item.Detail, Fix: fix,
		})
	}
	return findings
}
