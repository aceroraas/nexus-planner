package runner

import (
	"testing"
	"time"

	"nexus/internal/jev"
	"nexus/internal/opencode"
	"nexus/internal/planner"
)

func TestRunnerAmbiguousReplyMarksUncertainAllLayers(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}, replyErr: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 503, Detail: "no disponible"}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-uncertain-runner", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("reply ambiguo no debe reportar auto-aprobado")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("security ambigua runner = %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if !p.AutoApproved || p.ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("step ambiguo runner = %+v", p)
	}
	if rs.JevPermissions[0].ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("step en memoria ambiguo = %+v", rs.JevPermissions[0])
	}
	// Vaciar aprendizaje during the lease keeps the uncertain trace.
	if err := store.ClearLearning(ctx); err != nil {
		t.Fatal(err)
	}
	sec, _ = store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || !sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateUncertain {
		t.Fatalf("vaciado borró traza incierta runner: %+v", sec)
	}
}

func TestRunnerDefinitiveReplyMarksNotApplied(t *testing.T) {
	ctx, store, run := e3Fixture(t, planner.JevModeOn, "", []planner.Step{{Title: "Uno", Prompt: "uno"}})
	plan, _ := store.GetPlan(ctx, run.PlanID)
	judge := &featureJudge{scriptedJudge: &scriptedJudge{}, permDecision: permissionDecision(jev.PermissionRiskLow, 0.96)}
	oc := &permissionOC{scriptedOC: &scriptedOC{}, replyErr: &opencode.HTTPError{Method: "POST", Path: "/reply", StatusCode: 400, Detail: "inválido"}}
	r := New(store, oc, "", time.Minute, nil)
	r.SetJev(judge)
	rs := run.Steps[0]
	item := opencode.PermissionRequest{ID: "perm-400-runner", SessionID: "ses_1", Action: "bash", Resources: []string{"go test ./..."}}
	if r.autoApprovePermission(ctx, plan.ProjectID, run.ID, &rs, item) {
		t.Fatal("reply 400 no debe auto-aprobar")
	}
	sec, _ := store.SecurityPermissionAudits(ctx, plan.ProjectID)
	if len(sec) != 1 || sec[0].AutoApproved || sec[0].ReplyState != planner.PermissionReplyStateNotApplied {
		t.Fatalf("security tras 400 runner = %+v", sec)
	}
	got, _ := store.GetRun(ctx, run.ID)
	p := got.Steps[0].JevPermissions[0]
	if p.AutoApproved || p.ReplyState != planner.PermissionReplyStateNotApplied {
		t.Fatalf("step tras 400 runner = %+v", p)
	}
}
