package planner

import (
	"context"
	"fmt"
)

// PlanStepHistory aggregates immutable run history for one step of a plan.
type PlanStepHistory struct {
	StepID          string         `json:"step_id"`
	Title           string         `json:"title"`
	Model           string         `json:"model,omitempty"`
	Runs            int            `json:"runs"`
	Completed       int            `json:"completed"`
	Failed          int            `json:"failed"`
	AvgCostUSD      float64        `json:"avg_cost_usd"`
	AvgInputTokens  int            `json:"avg_input_tokens"`
	AvgOutputTokens int            `json:"avg_output_tokens"`
	Decisions       map[string]int `json:"decisions"`
	Fallbacks       int            `json:"fallbacks"`
	Retries         int            `json:"retries"`
	Escalations     int            `json:"escalations"`
	Routing         map[string]int `json:"routing"`
	LastChoice      string         `json:"last_choice,omitempty"`
	LastProbability float64        `json:"last_probability,omitempty"`
}

// PlanHistory is the bounded, deterministic history summary of a plan.
type PlanHistory struct {
	PlanID            string            `json:"plan_id"`
	PlanName          string            `json:"plan_name"`
	PlanDescription   string            `json:"plan_description,omitempty"`
	TotalRuns         int               `json:"total_runs"`
	CompletedRuns     int               `json:"completed_runs"`
	FailedRuns        int               `json:"failed_runs"`
	CanceledRuns      int               `json:"canceled_runs"`
	TotalCostUSD      float64           `json:"total_cost_usd"`
	AvgCostCompleted  float64           `json:"avg_cost_completed_usd"`
	TotalJevCostUSD   float64           `json:"total_jev_cost_usd"`
	TotalInputTokens  int               `json:"total_input_tokens"`
	TotalOutputTokens int               `json:"total_output_tokens"`
	Steps             []PlanStepHistory `json:"steps"`
	Signals           []string          `json:"signals"`
}

// PlanHistory walks the latest runs of a plan (bounded to limit) and builds
// cost, token and Jev-decision stats per current plan step plus a few
// deterministic signals. It never mutates runs or the plan.
func (s *Store) PlanHistory(ctx context.Context, planID string, limit int) (PlanHistory, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	plan, err := s.GetPlan(ctx, planID)
	if err != nil {
		return PlanHistory{}, err
	}
	h := PlanHistory{
		PlanID: plan.ID, PlanName: plan.Name, PlanDescription: plan.Description,
	}
	index := map[string]int{}
	for _, st := range plan.Steps {
		index[st.ID] = len(h.Steps)
		h.Steps = append(h.Steps, PlanStepHistory{
			StepID: st.ID, Title: st.Title, Model: st.Model,
			Decisions: map[string]int{}, Routing: map[string]int{},
		})
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM runs WHERE plan_id=? ORDER BY started_at DESC LIMIT ?`, planID, limit)
	if err != nil {
		return PlanHistory{}, err
	}
	var runIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return PlanHistory{}, err
		}
		runIDs = append(runIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return PlanHistory{}, err
	}
	rows.Close()
	h.TotalRuns = len(runIDs)
	stepCosts := make([]float64, len(h.Steps))
	stepInput := make([]int, len(h.Steps))
	stepOutput := make([]int, len(h.Steps))
	completedCost := 0.0
	for _, id := range runIDs {
		run, err := s.GetRun(ctx, id)
		if err != nil {
			return PlanHistory{}, err
		}
		switch run.Status {
		case RunCompleted:
			h.CompletedRuns++
		case RunFailed:
			h.FailedRuns++
		case RunCanceled:
			h.CanceledRuns++
		}
		runCost := 0.0
		for _, rs := range run.Steps {
			runCost += rs.CostUSD
			h.TotalInputTokens += rs.InputTokens
			h.TotalOutputTokens += rs.OutputTokens
			idx, ok := index[rs.StepID]
			if !ok {
				// A run snapshot can reference an older/removed step; keep it
				// visible as its own row instead of losing its history.
				idx = len(h.Steps)
				index[rs.StepID] = idx
				h.Steps = append(h.Steps, PlanStepHistory{
					StepID: rs.StepID, Title: rs.Title, Model: rs.Model,
					Decisions: map[string]int{}, Routing: map[string]int{},
				})
				stepCosts = append(stepCosts, 0)
				stepInput = append(stepInput, 0)
				stepOutput = append(stepOutput, 0)
			}
			sh := &h.Steps[idx]
			if sh.Model == "" {
				sh.Model = rs.Model
			}
			sh.Runs++
			switch rs.Status {
			case StepCompleted:
				sh.Completed++
			case StepFailed:
				sh.Failed++
			}
			stepCosts[idx] += rs.CostUSD
			stepInput[idx] += rs.InputTokens
			stepOutput[idx] += rs.OutputTokens
			for _, d := range rs.JevDecisions {
				h.TotalJevCostUSD += d.CostUSD
				if d.Mode == "" {
					continue
				}
				if d.Fallback {
					sh.Fallbacks++
					continue
				}
				if d.Choice != "" {
					sh.Decisions[d.Choice]++
					if d.Choice == "retry" && d.Applied {
						sh.Retries++
					}
					if d.Choice == "escalate" && d.Applied {
						sh.Escalations++
					}
				}
				if d.Choice != "" {
					sh.LastChoice = d.Choice
					sh.LastProbability = d.Probability
				}
			}
			if rs.JevRouting != nil {
				h.TotalJevCostUSD += rs.JevRouting.CostUSD
				if rs.JevRouting.Fallback {
					sh.Fallbacks++
				}
				if rs.JevRouting.Choice != "" {
					sh.Routing[rs.JevRouting.Choice]++
				}
			}
			for _, p := range rs.JevPermissions {
				h.TotalJevCostUSD += p.CostUSD
				if p.Fallback {
					sh.Fallbacks++
				}
			}
		}
		h.TotalCostUSD += runCost
		if run.Status == RunCompleted {
			completedCost += runCost
		}
	}
	if h.CompletedRuns > 0 {
		h.AvgCostCompleted = completedCost / float64(h.CompletedRuns)
	}
	for i := range h.Steps {
		if h.Steps[i].Runs > 0 {
			n := float64(h.Steps[i].Runs)
			h.Steps[i].AvgCostUSD = stepCosts[i] / n
			h.Steps[i].AvgInputTokens = int(float64(stepInput[i]) / n)
			h.Steps[i].AvgOutputTokens = int(float64(stepOutput[i]) / n)
		}
		if h.Steps[i].Runs > 0 && h.Steps[i].Failed == h.Steps[i].Runs {
			h.Signals = append(h.Signals, fmt.Sprintf("El paso «%s» falla en %d de %d ejecuciones.", h.Steps[i].Title, h.Steps[i].Failed, h.Steps[i].Runs))
		} else if h.Steps[i].Runs >= 2 && h.Steps[i].Failed > 0 && h.Steps[i].Failed*2 >= h.Steps[i].Runs {
			h.Signals = append(h.Signals, fmt.Sprintf("El paso «%s» falla en %d de %d ejecuciones.", h.Steps[i].Title, h.Steps[i].Failed, h.Steps[i].Runs))
		}
		if h.Steps[i].Retries > 0 {
			h.Signals = append(h.Signals, fmt.Sprintf("Jev pidió reintentar «%s» %d veces.", h.Steps[i].Title, h.Steps[i].Retries))
		}
		if h.Steps[i].Escalations > 0 {
			h.Signals = append(h.Signals, fmt.Sprintf("Jev pidió escalar «%s» %d veces.", h.Steps[i].Title, h.Steps[i].Escalations))
		}
		if h.Steps[i].Fallbacks > 0 {
			h.Signals = append(h.Signals, fmt.Sprintf("«%s» tuvo %d juicios de Jev en fallback.", h.Steps[i].Title, h.Steps[i].Fallbacks))
		}
		if n := h.Steps[i].Routing["strong"]; n > 0 {
			h.Signals = append(h.Signals, fmt.Sprintf("Jev sugirió modelo fuerte para «%s» %d veces.", h.Steps[i].Title, n))
		}
	}
	if h.TotalRuns == 0 {
		h.Signals = append(h.Signals, "Todavía no hay runs de este plan.")
	}
	return h, nil
}
