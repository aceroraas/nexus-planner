// Package permissions resolves tool-level opencode permission requests for a
// run. The web UI and Telegram both use the same validation path.
package permissions

import (
	"context"
	"fmt"
	"strings"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

type Service struct {
	store *planner.Store
	oc    *opencode.Client
}

func New(store *planner.Store, oc *opencode.Client) *Service {
	return &Service{store: store, oc: oc}
}

func (s *Service) ReplyPermission(ctx context.Context, runID, requestID, decision string) error {
	if s.oc == nil {
		return opencode.ErrUnavailable
	}
	decision = strings.TrimSpace(decision)
	if decision != "once" && decision != "always" && decision != "reject" {
		return fmt.Errorf("decisión inválida: usá once, always o reject")
	}
	run, err := s.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	plan, err := s.store.GetPlan(ctx, run.PlanID)
	if err != nil {
		return err
	}
	project, err := s.store.GetProject(ctx, plan.ProjectID)
	if err != nil {
		return err
	}
	sessions := map[string]bool{}
	for _, step := range run.Steps {
		if step.SessionID != "" {
			sessions[step.SessionID] = true
		}
	}
	items, err := s.oc.Permissions(ctx, project.Path)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID == requestID && sessions[item.SessionID] {
			claimOwner := planner.NewPermissionClaimOwner("human-run")
			claimed, claimErr := s.store.ClaimPermissionReply(ctx, item.SessionID, item.ID, claimOwner)
			if claimErr != nil {
				return claimErr
			}
			if !claimed {
				return planner.ErrPermissionClaimed
			}
			owned, ownErr := s.store.RenewPermissionReplyClaim(ctx, item.SessionID, item.ID, claimOwner)
			if ownErr != nil || !owned {
				_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
				return planner.ErrPermissionClaimed
			}
			if decision == "always" {
				_ = s.store.SetToolPolicy(ctx, project.ID, item.Action, "allow")
			}
			replyCtx, cancel := context.WithTimeout(ctx, planner.PermissionReplyTimeout)
			err = s.oc.ReplyPermission(replyCtx, item.SessionID, item.ID, decision, "")
			cancel()
			if err != nil {
				if opencode.IsDefinitivePermissionError(err) {
					_ = s.store.ReleasePermissionReplyOwned(context.Background(), item.SessionID, item.ID, claimOwner)
				} else {
					_ = s.store.MarkPermissionReplyUncertain(context.Background(), project.ID, run.ID, item.SessionID, item.ID)
				}
				return err
			}
			_, _ = s.store.MarkPermissionReplyCompletedOwned(context.Background(), item.SessionID, item.ID, claimOwner)
			_ = s.store.ResolvePermissionDecision(ctx, project.ID, run.ID, item.SessionID, item.ID, decision, s.store.TelemetryEnabled(ctx))
			return nil
		}
	}
	return fmt.Errorf("permiso no encontrado para esta ejecución")
}
