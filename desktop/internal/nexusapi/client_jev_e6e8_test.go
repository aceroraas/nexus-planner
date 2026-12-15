package nexusapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJevCalibrationLabelAndClassifyClient(t *testing.T) {
	seen := []string{}
	bodies := map[string]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if r.Body != nil {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil && len(body) > 0 {
				bodies[r.Method+" "+r.URL.Path] = body
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/jev/calibration":
			_, _ = w.Write([]byte(`{
				"project_id":"p1","records":2,"ready_for_on":false,
				"types":[{"type":"permission","total":2,"labeled":1,"hits":1,"false_positives":0,
					"damaging_false_positives":0,"destructive_auto_approved":0,"fp_upper_95":0.79,
					"near_threshold":1,"near_threshold_labeled":1,
					"buckets":[{"label":"0.95-1.00","total":1,"labeled":1,"hits":1,"fp_upper_95":0.79}]}],
				"criterion":{"min_permission_decisions":100,"ready":false,"reasons":["permisos etiquetados: 1/100"]},
				"notes":["nota"]
			}`))
		case "POST /api/jev/decisions/d1/outcome":
			w.Write([]byte(`{"ok":true,"type":"permission"}`))
		case "POST /api/permissions/classify":
			_, _ = w.Write([]byte(`{"classification":{"label":"destructive","order":0,"allowlisted":false,"destructive":true,"reason":"siempre humano"},"root_available":false,"note":"solo etiqueta"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := New(server.URL, "nexus", "")
	ctx := context.Background()

	report, err := client.JevCalibration(ctx, "p1")
	if err != nil {
		t.Fatalf("calibration: %v", err)
	}
	if report.Records != 2 || report.ReadyForOn || len(report.Types) != 1 || report.Types[0].Buckets[0].Hits != 1 ||
		!strings.Contains(report.Criterion.Reasons[0], "1/100") {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(strings.Join(seen, "\n"), "GET /api/jev/calibration?project_id=p1") {
		t.Fatalf("query no enviada: %v", seen)
	}

	if err := client.LabelJevDecision(ctx, "d1", "incorrect", "post_hoc", "revisado", true); err != nil {
		t.Fatalf("label: %v", err)
	}
	got := bodies["POST /api/jev/decisions/d1/outcome"]
	if got["outcome"] != "incorrect" || got["source"] != "post_hoc" || got["damaging"] != true {
		t.Fatalf("body label = %v", got)
	}

	cls, err := client.ClassifyPermission(ctx, "p1", "bash", []string{"rm -rf /tmp/x"}, "")
	if err != nil || cls.Label != "destructive" || !cls.Destructive || cls.Order != 0 || cls.Reason == "" {
		t.Fatalf("classify = %+v, %v", cls, err)
	}
}
