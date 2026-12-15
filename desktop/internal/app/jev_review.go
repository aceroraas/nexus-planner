package app

import (
	"fmt"
	"sort"
	"strings"

	"nexus/desktop/internal/nexusapi"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) reviewPlan(planID string) {
	if a.snapshot().busy {
		return
	}
	a.post(func(st *state) { st.busy, st.err, st.notice = true, "", "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		review, err := a.client.ReviewPlan(ctx, planID)
		if err != nil {
			a.post(func(st *state) {
				st.busy = false
				st.err = "No pude revisar el plan con Jev: " + err.Error()
			})
			return
		}
		a.post(func(st *state) {
			st.busy, st.err = false, ""
			st.planReview = &review
		})
	}()
}

func formatCounts(m map[string]int) string {
	if len(m) == 0 {
		return "—"
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		if m[key] > 0 {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, m[key]))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func (a *App) planReviewView(review nexusapi.PlanReview) {
	ui.Column().Style(card).Children(func() {
		ui.Row().Style(rowGap).Children(func() {
			ui.Text("Optimización con Jev").Style(body)
			ui.Spacer()
			ui.Text(fmt.Sprintf("%d runs · %d completados · %d fallidos", review.History.TotalRuns, review.History.CompletedRuns, review.History.FailedRuns)).Style(small)
		})
		ui.Text(fmt.Sprintf("Costo total US$ %.4f · promedio por completado US$ %.4f · costo Jev US$ %.6f",
			review.History.TotalCostUSD, review.History.AvgCostCompleted, review.History.TotalJevCostUSD)).Style(small)
		if len(review.Issues) > 0 {
			ui.Column().Style(s.Of(s.Gap(3))).Children(func() {
				for _, issue := range review.Issues {
					ui.Text("• " + issue).Style(s.Of(s.FontSize(12), s.TextColor(colorWarn)))
				}
			})
		}
		if review.Suggestion != nil {
			sg := review.Suggestion
			title := "Sugerencia de Jev"
			detail := ""
			switch {
			case !sg.Available:
				detail = sg.Reason
			case sg.Fallback:
				detail = "Fallback: " + sg.Reason
			default:
				label := "Revisión humana"
				switch sg.Choice {
				case "keep":
					label = "Mantener plan"
				case "adjust":
					label = "Ajustar plan"
				}
				detail = fmt.Sprintf("%s · %s (%.0f%% · umbral %.2f%s) · modelo %s",
					sg.Question, label, sg.Probability*100, sg.Threshold, map[bool]string{true: ", supera", false: ", no concluyente"}[sg.ThresholdMet], sg.ModelUsed)
			}
			ui.Text(title).Style(strongText)
			ui.Text(detail).Style(body)
		}
		for _, step := range review.History.Steps {
			ui.Text(fmt.Sprintf("%s · %d ejecuciones · %d✓ %d✗ · promedio US$ %.4f · decisiones: %s",
				step.Title, step.Runs, step.Completed, step.Failed, step.AvgCostUSD, formatCounts(step.Decisions))).Style(small, s.MaxLines(2))
		}
	})
}
