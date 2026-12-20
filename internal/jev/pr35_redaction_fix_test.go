package jev

import (
	"strings"
	"testing"

	"nexus/internal/planner"
)

func TestEncodersAndReportRedactLeaksPreservingLegit(t *testing.T) {
	leak := `Cookie sid=cookiesecret1 {"session":"sessionsecret1"} password="correct horse battery" del /q C:\Users\Alice\secret.txt ~alice/.ssh/id_rsa etc/shadow \\server\share\my documents\secret file.txt device_id=devicesecret1 head -n 5 secret.txt api_key apikeysecret1 net user alice Password123 /add format C: xcopy a b robocopy a b Invoke-Expression $x evilcmd --force; othercmd --run`
	forbidden := []string{
		"cookiesecret1", "sessionsecret1", "correct", "horse", "battery",
		"del /q", "Alice", "id_rsa", "etc/shadow", "secret file",
		"devicesecret1", "head -n", "apikeysecret1", "net user",
		"Password123", "format C:", "xcopy", "robocopy",
		"Invoke-Expression", "evilcmd", "othercmd",
	}
	question := "¿Debo usar git o env para esto?"
	cal, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "d1", Type: "step", ProjectID: "/home/alice/private",
		Question: question, Options: map[string]string{"git": "git", "env": "env", "malo": leak},
		Choice: "git", Probabilities: map[string]float64{"git": 0.4, "env": 0.6},
		OutcomeNote: leak, FallbackReason: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	learn, err := EncodeLearningJSONL([]planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: "/home/alice/private",
		Question: question, Options: map[string]string{"git": "git", "env": "env", "malo": leak},
		Choice: "env", OutcomeNote: leak, FallbackReason: leak, Action: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"calibration": cal, "learning": learn} {
		out := string(raw)
		for _, f := range forbidden {
			if strings.Contains(out, f) {
				t.Errorf("encoder %s filtró %q: %s", name, f, out)
			}
		}
		if !strings.Contains(out, question) || !strings.Contains(out, `"git"`) || !strings.Contains(out, `"env"`) {
			t.Errorf("encoder %s sobre-redactó legítimos: %s", name, out)
		}
	}

	report := BuildReport(planner.CalibrationData{ProjectID: "/home/alice/private"})
	if strings.Contains(report.ProjectID, "alice") {
		t.Fatalf("report emite project_id crudo: %q", report.ProjectID)
	}
	legacy := Calibrate("/home/alice/private", nil)
	if strings.Contains(legacy.ProjectID, "alice") {
		t.Fatalf("Calibrate emite project_id crudo: %q", legacy.ProjectID)
	}
	okReport := BuildReport(planner.CalibrationData{ProjectID: "proyecto-123"})
	if okReport.ProjectID != "proyecto-123" {
		t.Fatalf("report redactó project_id legítimo: %q", okReport.ProjectID)
	}
}

// Re-review round: the new header/PII/registry/command patterns must not
// leak through either JSONL encoder or the report, and the legitimate
// collocations/comparisons must survive the encoders.
func TestEncodersAndReportRedactRerunLeaksPreservingLegit(t *testing.T) {
	leak := `Ocp-Apim-Subscription-Key: subkeysecret1 Master-Key: masterkeysecret1 passphrase=passsecret1 verification_code=verifsecret1 id-Pwd=pwdsecret1 https://app.example/callback?code=oauthsecret1 https://blob.example/f?sv=2020-08-04&sig=sassecret1 Authorization: Digest username="alice", nonce="noncesecret", response="responsesecret" {\"password\":\"escapedsecret1\"} password%3Durlsecret1 ssn=123-45-6789 cpf=123.456.789-09 card_number=4111111111111111 uuid=550e8400-e29b-41d4-a716-446655440000 {"username":"alice.smith"} vssadmin delete shadows wbadmin ntdsutil psexec osascript -e findstr /s setx sops -d age -d reboot now poweroff dmesg | lsblk getent shadow history -c mimikatz procdump dsquery nltest klist vaultcmd get-childitem invoke-command new-localuser clear-history HKLM\SOFTWARE\Secret HKCU\Software\Secret HKEY_LOCAL_MACHINE\SYSTEM`
	forbidden := []string{
		"subkeysecret1", "masterkeysecret1", "passsecret1", "verifsecret1",
		"pwdsecret1", "oauthsecret1", "sassecret1", "noncesecret",
		"responsesecret", "escapedsecret1", "urlsecret1", "123-45-6789",
		"123.456.789-09", "4111111111111111", "550e8400", "alice.smith",
		"vssadmin", "wbadmin", "ntdsutil", "psexec", "osascript", "findstr",
		"setx", "sops", "reboot now", "poweroff", "dmesg", "lsblk",
		"getent", "history -c", "mimikatz", "procdump", "dsquery", "nltest",
		"klist", "vaultcmd", "get-childitem", "invoke-command",
		"new-localuser", "clear-history", "HKLM", "HKCU", "HKEY_LOCAL_MACHINE",
	}
	legit := []string{
		"auth token rotation policy",
		"bearer token authentication",
		"session token handling",
		"cookie session management",
		"token economy and auth standards",
		"head count planning",
		"format options for the report",
		"net revenue growth",
		"docker compose vs kubernetes",
		"¿Debo usar git o env para esto?",
	}
	options := map[string]string{"git": "git", "env": "env", "malo": leak}
	for i, phrase := range legit {
		options[string(rune('a'+i))] = phrase
	}
	cal, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "d1", Type: "step", ProjectID: "uuid=550e8400-e29b-41d4-a716-446655440000",
		Question: legit[0], Options: options,
		Choice: "git", Probabilities: map[string]float64{"git": 0.4, "env": 0.6},
		OutcomeNote: leak, FallbackReason: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	learn, err := EncodeLearningJSONL([]planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: "uuid=550e8400-e29b-41d4-a716-446655440000",
		Question: legit[0], Options: options,
		Choice: "env", OutcomeNote: leak, FallbackReason: leak, Action: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"calibration": cal, "learning": learn} {
		out := string(raw)
		for _, f := range forbidden {
			if strings.Contains(out, f) {
				t.Errorf("encoder %s filtró %q: %s", name, f, out)
			}
		}
		for _, phrase := range legit {
			if !strings.Contains(out, phrase) {
				t.Errorf("encoder %s sobre-redactó %q: %s", name, phrase, out)
			}
		}
		if !strings.Contains(out, `"git"`) || !strings.Contains(out, `"env"`) {
			t.Errorf("encoder %s sobre-redactó git/env: %s", name, out)
		}
	}

	report := BuildReport(planner.CalibrationData{
		ProjectID: "uuid=550e8400-e29b-41d4-a716-446655440000",
		Fallbacks: []planner.CalibrationFallbackAggregate{
			{ProjectID: "p1", DecisionType: "step", Reason: leak, Count: 1},
			{ProjectID: "p1", DecisionType: "step", Reason: legit[0], Count: 1},
		},
	})
	if strings.Contains(report.ProjectID, "550e8400") {
		t.Fatalf("report emite project_id crudo: %q", report.ProjectID)
	}
	foundLegit := false
	for _, f := range report.FallbacksByReason {
		for _, forbiddenText := range forbidden {
			if strings.Contains(f.Reason, forbiddenText) {
				t.Fatalf("report filtró %q en motivo %q", forbiddenText, f.Reason)
			}
		}
		if f.Reason == legit[0] {
			foundLegit = true
		}
	}
	if !foundLegit {
		t.Fatalf("report sobre-redactó motivo legítimo: %+v", report.FallbacksByReason)
	}
}

// XML/env-path/birth/phone/IBAN patterns must not leak through either
// JSONL encoder or the report, and the minor-observation phrases survive.
func TestEncodersAndReportRedactXMLPhoneIBANLeaksPreservingLegit(t *testing.T) {
	leak := `<password>xmlsecret1</password> <token>xmlsecret2</token> <api-key>xmlsecret3</api-key> <secret>xmlsecret4</secret> <credential>xmlsecret5</credential> <auth>xmlsecret6</auth> $HOME/.config/app/credentials %USERPROFILE%\Documents\secret.txt %APPDATA%\app\config.json birth_date=1990-01-15 dob=1990-01-15 +55 51 99999-8888 (51) 99999-8888 DE89370400440532013000 DE89 3704 0044 0532 0130 00 service-account.json systeminfo BR970036030500001000979549314 BR97-0036-0305-0000-1000-9795-4931-4 DE89.3704.0044.0532.0130.00 (51)999998888 51 999998888 +55 51 9 9999-8888 +54 9 11 1234-5678 &quot;password&quot;:&quot;entitysecret1&quot; &#x22;api_key&#x22;:&#x22;entitysecret2&#x22; fecha_nacimiento: 15/01/1990 dataNascimento=15/01/1990 born on 1990-01-15 %HOMEDRIVE%%HOMEPATH%\secret.txt`
	forbidden := []string{
		"xmlsecret1", "xmlsecret2", "xmlsecret3", "xmlsecret4",
		"xmlsecret5", "xmlsecret6", "$HOME", "USERPROFILE", "APPDATA",
		"secret.txt", "1990-01-15", "99999-8888",
		"DE89370400440532013000", "3704", "service-account", "systeminfo",
		"BR970036030500001000979549314", "9795", "4931", "999998888",
		"1234-5678", "entitysecret1", "entitysecret2", "15/01/1990",
		"HOMEDRIVE", "HOMEPATH",
	}
	legit := []string{
		"ssh key authentication guide",
		"passport renewal appointment",
		"auth token rotation policy",
		"¿Debo usar git o env para esto?",
		"versión 1.2.3 puerto 8080 año 2026 pedido 12345",
		"&quot;title&quot;:&quot;hola mundo&quot;",
		"born in Cachoeirinha",
		"fecha de nacimiento es requerida",
	}
	options := map[string]string{"git": "git", "env": "env", "malo": leak}
	for i, phrase := range legit {
		options[string(rune('a'+i))] = phrase
	}
	cal, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "git", Probabilities: map[string]float64{"git": 0.4, "env": 0.6},
		OutcomeNote: leak, FallbackReason: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	learn, err := EncodeLearningJSONL([]planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "env", OutcomeNote: leak, FallbackReason: leak, Action: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"calibration": cal, "learning": learn} {
		out := string(raw)
		for _, f := range forbidden {
			if strings.Contains(out, f) {
				t.Errorf("encoder %s filtró %q: %s", name, f, out)
			}
		}
		for _, phrase := range legit {
			if !strings.Contains(out, phrase) {
				t.Errorf("encoder %s sobre-redactó %q: %s", name, phrase, out)
			}
		}
		if !strings.Contains(out, `"git"`) || !strings.Contains(out, `"env"`) {
			t.Errorf("encoder %s sobre-redactó git/env: %s", name, out)
		}
	}

	report := BuildReport(planner.CalibrationData{
		ProjectID: leak,
		Fallbacks: []planner.CalibrationFallbackAggregate{
			{ProjectID: "p1", DecisionType: "step", Reason: leak, Count: 1},
			{ProjectID: "p1", DecisionType: "step", Reason: legit[0], Count: 1},
		},
	})
	for _, f := range forbidden {
		if strings.Contains(report.ProjectID, f) {
			t.Fatalf("report emite project_id crudo %q: %q", f, report.ProjectID)
		}
	}
	foundLegit := false
	for _, f := range report.FallbacksByReason {
		for _, forbiddenText := range forbidden {
			if strings.Contains(f.Reason, forbiddenText) {
				t.Fatalf("report filtró %q en motivo %q", forbiddenText, f.Reason)
			}
		}
		if f.Reason == legit[0] {
			foundLegit = true
		}
	}
	if !foundLegit {
		t.Fatalf("report sobre-redactó motivo legítimo: %+v", report.FallbacksByReason)
	}
}

// Round 5 patterns alone (no command words that would redact the whole
// blob) must not leak through either JSONL encoder or the report.
func TestEncodersAndReportRedactRound5LeaksPreservingLegit(t *testing.T) {
	leak := `BR970036030500001000979549314 BR97 0036 0305 0000 1000 9795 4931 4 DE89.3704.0044.0532.0130.00 (51)999998888 51 999998888 51 9 9999-8888 +55 51 9 9999-8888 +54 9 11 1234-5678 &quot;password&quot;:&quot;entitysecret1&quot; &#34;password&#34;:&#34;entitysecret2&#34; &#x22;api_key&#x22;:&#x22;entitysecret3&#x22; &apos;password&apos;:&apos;entitysecret4&apos; fecha_nacimiento: 15/01/1990 data_nascimento: 15/01/1990 nacimiento=15/01/1990 born=1990-01-15 born on 1990-01-15 fechaNacimiento=15/01/1990 dataNascimento=15/01/1990 %HOMEDRIVE%%HOMEPATH%\secret.txt`
	forbidden := []string{
		"BR970036030500001000979549314", "9795", "4931", "3704",
		"999998888", "9999-8888", "1234-5678", "entitysecret1",
		"entitysecret2", "entitysecret3", "entitysecret4", "15/01/1990",
		"1990-01-15", "HOMEDRIVE", "HOMEPATH", "secret.txt",
	}
	legit := []string{
		"puerto 8080 año 2026 pedido 12345",
		"&quot;title&quot;:&quot;hola mundo&quot;",
		"born in Cachoeirinha",
		"fecha de nacimiento es requerida",
		"¿Debo usar git o env para esto?",
	}
	options := map[string]string{"git": "git", "env": "env", "malo": leak}
	for i, phrase := range legit {
		options[string(rune('a'+i))] = phrase
	}
	cal, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "git", Probabilities: map[string]float64{"git": 0.4, "env": 0.6},
		OutcomeNote: leak, FallbackReason: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	learn, err := EncodeLearningJSONL([]planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "env", OutcomeNote: leak, FallbackReason: leak, Action: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"calibration": cal, "learning": learn} {
		out := string(raw)
		for _, f := range forbidden {
			if strings.Contains(out, f) {
				t.Errorf("encoder %s filtró %q: %s", name, f, out)
			}
		}
		for _, phrase := range legit {
			if !strings.Contains(out, phrase) {
				t.Errorf("encoder %s sobre-redactó %q: %s", name, phrase, out)
			}
		}
	}

	report := BuildReport(planner.CalibrationData{
		ProjectID: leak,
		Fallbacks: []planner.CalibrationFallbackAggregate{
			{ProjectID: "p1", DecisionType: "step", Reason: leak, Count: 1},
			{ProjectID: "p1", DecisionType: "step", Reason: legit[0], Count: 1},
		},
	})
	for _, f := range forbidden {
		if strings.Contains(report.ProjectID, f) {
			t.Fatalf("report emite project_id crudo %q: %q", f, report.ProjectID)
		}
	}
	foundLegit := false
	for _, f := range report.FallbacksByReason {
		for _, forbiddenText := range forbidden {
			if strings.Contains(f.Reason, forbiddenText) {
				t.Fatalf("report filtró %q en motivo %q", forbiddenText, f.Reason)
			}
		}
		if f.Reason == legit[0] {
			foundLegit = true
		}
	}
	if !foundLegit {
		t.Fatalf("report sobre-redactó motivo legítimo: %+v", report.FallbacksByReason)
	}
}

// Round 6 patterns (IBAN separators/bad checksum, dotted BR phones,
// unicode-escaped JSON, birthday dates) must not leak through either
// JSONL encoder or the report, and ISBN/born prose survives.
func TestEncodersAndReportRedactRound6LeaksPreservingLegit(t *testing.T) {
	leak := "DE89\t3704\t0044\t0532\t0130\t00 DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000 DE89  3704  0044  0532  0130  00 IBAN: DE88 3704 0044 0532 0130 00 ES92 2100 0418 4502 0005 1332 (51) 99999.8888 51.99999.8888 (51) 3333.4444 telefone: (51) 99999.8888 {\\u0022password\\u0022:\\u0022unicodesecret1\\u0022} cumpleaños: 15/01/1990 aniversário em 15 de janeiro de 1990 birthday: January 15, 1990"
	forbidden := []string{
		"DE89", "DE88", "3704", "0130", "ES92", "2100", "1332",
		"99999.8888", "3333.4444", "unicodesecret1",
		"15/01/1990", "janeiro", "January",
	}
	legit := []string{
		"born yesterday",
		"newborn baby care",
		"ISBN 978-3-16-148410-0",
		"birthday party tomorrow",
		"¿Debo usar git o env para esto?",
	}
	options := map[string]string{"git": "git", "env": "env", "malo": leak}
	for i, phrase := range legit {
		options[string(rune('a'+i))] = phrase
	}
	cal, err := EncodeCalibrationJSONL([]planner.JevAuditRecord{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "git", Probabilities: map[string]float64{"git": 0.4, "env": 0.6},
		OutcomeNote: leak, FallbackReason: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	learn, err := EncodeLearningJSONL([]planner.LearningDecision{{
		DecisionID: "d1", Type: "step", ProjectID: leak,
		Question: legit[0], Options: options,
		Choice: "env", OutcomeNote: leak, FallbackReason: leak, Action: leak,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"calibration": cal, "learning": learn} {
		out := string(raw)
		for _, f := range forbidden {
			if strings.Contains(out, f) {
				t.Errorf("encoder %s filtró %q: %s", name, f, out)
			}
		}
		for _, phrase := range legit {
			if !strings.Contains(out, phrase) {
				t.Errorf("encoder %s sobre-redactó %q: %s", name, phrase, out)
			}
		}
	}

	report := BuildReport(planner.CalibrationData{
		ProjectID: leak,
		Fallbacks: []planner.CalibrationFallbackAggregate{
			{ProjectID: "p1", DecisionType: "step", Reason: leak, Count: 1},
			{ProjectID: "p1", DecisionType: "step", Reason: legit[0], Count: 1},
		},
	})
	for _, f := range forbidden {
		if strings.Contains(report.ProjectID, f) {
			t.Fatalf("report emite project_id crudo %q: %q", f, report.ProjectID)
		}
	}
	foundLegit := false
	for _, f := range report.FallbacksByReason {
		for _, forbiddenText := range forbidden {
			if strings.Contains(f.Reason, forbiddenText) {
				t.Fatalf("report filtró %q en motivo %q", forbiddenText, f.Reason)
			}
		}
		if f.Reason == legit[0] {
			foundLegit = true
		}
	}
	if !foundLegit {
		t.Fatalf("report sobre-redactó motivo legítimo: %+v", report.FallbacksByReason)
	}
}
