package planner

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// dobKeyAlt matches birth-date key names in English, Spanish and
// Portuguese, with or without the preposition and in camelCase
// (fecha_nacimiento, fechaNacimiento, data de nascimento, nacimiento,
// born). "dob" stays out: it would make "adobe" a sensitive key.
const dobKeyAlt = `fecha(?:[ _-]?de)?[ _-]?nacimiento|data(?:[ _-]?de)?[ _-]?nascimento|birth[ _-]?date|date[ _-]?of[ _-]?birth|nacimiento|nascimento|born`

const monthAlt = `january|february|march|april|may|june|july|august|september|october|november|december|enero|febrero|marzo|abril|mayo|junio|julio|agosto|septiembre|setiembre|octubre|noviembre|diciembre|janeiro|fevereiro|março|marco|maio|junho|julho|setembro|outubro|novembro|dezembro|jan|feb|mar|apr|jun|jul|aug|sep|sept|oct|nov|dec|ene|abr|ago|dic|fev|mai|set|out|dez`

// dateValueAlt matches a full date value, numeric or with a month name
// (1990-01-15, 15/01/1990, January 15, 1990, 15 de enero de 1990), so a
// multi-word birth date is redacted whole instead of only its first token.
const dateValueAlt = `(?:\d{4}-\d{2}-\d{2}|\d{1,2}[/.-]\d{1,2}[/.-]\d{2,4}|(?:` + monthAlt + `)\.?\s+\d{1,2}(?:st|nd|rd|th)?(?:,?\s+\d{4})?|\d{1,2}(?:st|nd|rd|th)?\s+(?:de\s+)?(?:` + monthAlt + `)\.?(?:\s+de)?(?:\s+\d{4})?)`

// fullDateValueAlt is dateValueAlt with a mandatory four-digit year. It
// gates the birthday keys below (cumpleaños/aniversário/birthday): those
// words also name a party or a company anniversary, so only a complete
// date with its year is birth-date material ("birthday: January 15,
// 1990" redacts, "birthday party tomorrow" and "cumpleaños: 15 de
// enero" stay). The YMD form takes -, / or . separators
// (1990-01-15, 1990/01/15, 1990.01.15).
const fullDateValueAlt = `(?:\d{4}[-/.]\d{1,2}[-/.]\d{1,2}|\d{1,2}[/.-]\d{1,2}[/.-]\d{4}|(?:` + monthAlt + `)\.?\s+\d{1,2}(?:st|nd|rd|th)?,?\s+\d{4}|\d{1,2}(?:st|nd|rd|th)?\s+(?:de\s+)?(?:` + monthAlt + `)\.?(?:\s+de)?\s+\d{4})`

// winEnvVarAlt matches a Windows environment variable name inside %...%:
// a known variable in any case, or any uppercase name.
const winEnvVarAlt = `(?:(?i:userprofile|appdata|localappdata|home|homedrive|homepath|temp|tmp|programfiles(?:\(x86\))?|programdata|systemroot|windir|systemdrive|public|allusersprofile|onedrive|username|userdomain|computername|logonserver|comspec|path)|[A-Z][A-Z0-9_()]+)`

// secretKeyAlt matches key names whose value is a secret however it is
// separated (key=value, key: value, key value, "key": "value").
const secretKeyAlt = `api[_-]?key|access[_-]?key(?:_id)?|secret[_-]?key|secret[_-]?access[_-]?key|private[_-]?key|master[_-]?key|subscription[_-]?key|client[_-]?secret|access[_-]?token|refresh[_-]?token|session[_-]?token|id[_-]?token|auth[_-]?token|csrf[_-]?token|xsrf[_-]?token|verification[ _-]?code|(?:auth|oauth|access|login|security|confirmation|reset|recovery|mfa|totp|otp|pin)[ _-]?code|card[_-]?(?:number|num)|credit[_-]?card|social[_-]?security(?:[_-]?number)?|national[_-]?id|tax[_-]?id|passport(?:[_-]?number)?|` + dobKeyAlt + `|user[_-]?name|username|passphrase|secret|password|passwd|pwd|token|session|auth|cookie|set-cookie|authorization|authentication|proxy-authorization|credential|signature|csrf|xsrf|sid|bearer|jwt|otp|pin|uuid|guid|ssn|cpf|cnpj|iban|login`

var redactionRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// PEM blocks, including truncated headers without END.
	{regexp.MustCompile(`(?s)-----BEGIN [^-]+-----.*`), "[REDACTADO]"},
	{regexp.MustCompile(`-----END [^-]+-----`), "[REDACTADO]"},
	// Quoted secret values, including passphrases with spaces:
	// password="correct horse battery", api_key='my secret phrase'.
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `)\b\s*[:=]\s*"(?:[^"\\]|\\.)*"`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `)\b\s*[:=]\s*'(?:[^'\\]|\\.)*'`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:` + secretKeyAlt + `)\s*[:=]\s*"(?:[^"\\]|\\.)*"`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:` + secretKeyAlt + `)\s*[:=]\s*'(?:[^'\\]|\\.)*'`), "[REDACTADO]"},
	// Secret key followed by a quoted value without separator: token "a b c".
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `)\b\s+"(?:[^"\\]|\\.)*"`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `)\b\s+'(?:[^'\\]|\\.)*'`), `${1}=[REDACTADO]`},
	// JSON/object entries with sensitive keys, quoted or bare values:
	// {"session":"..."}, {"auth":123}, {"device_id":"..."}.
	{regexp.MustCompile(`(?i)["'][^"']*(?:` + secretKeyAlt + `|[_-]id|Id|user|account|tenant)[^"']*["']\s*:\s*["'][^"']*["']`), `"[REDACTADO]"`},
	{regexp.MustCompile(`(?i)["'](?:` + secretKeyAlt + `|[A-Za-z0-9]+[_-]id|[A-Za-z0-9]+Id|user|account|tenant)["']\s*:\s*[^\s,}\]]+`), `"[REDACTADO]"`},
	// HTTP credentials and cookies with separator. Authorization-style
	// headers carry multi-field values (Digest username=..., nonce=...,
	// response=...; AWS4 Credential=..., Signature=...), so the whole
	// rest of the line is credential material. JSON entries above have
	// already been replaced, so this cannot swallow following JSON fields.
	{regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|www-authenticate|proxy-authenticate|authentication-info|proxy-authentication-info)\s*[:=]\s*[^\r\n]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*[:=]\s*[^\r\n]+`), `${1}=[REDACTADO]`},
	// A passphrase is multi-word by definition, quoted or not.
	{regexp.MustCompile(`(?i)\b(passphrase|pass[ _-]phrase)\s*[:=]\s*[^\r\n]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(authentication)\s*[:=]\s*(?:(?:bearer|basic|token|digest|negotiate|ntlm|apikey|api-key|bot)\s+)?["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	// Segmented credential keys however they are joined:
	// Ocp-Apim-Subscription-Key:, Master-Key:, X-Auth-Token:, id-Pwd=,
	// custom_secret_header=. The sensitive word must be a whole segment,
	// so monkey=/keyboard= are not caught by the "key" segment.
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9]+(?:[-_][A-Za-z0-9]+)*[-_](?:key|token|secret|password|passwd|passphrase|pwd|auth|credential|signature|cookie|session)(?:[-_][A-Za-z0-9]+)*\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// CamelCase credential keys: MasterKey=, SubscriptionKey=, CustomToken=.
	{regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*(?:Key|Token|Secret|Password|Passphrase|Credential|Pwd)\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// Bearer/Basic/Digest scheme values are handled by redactAuthSchemes,
	// which preserves prose collocations ("bearer token authentication").
	{regexp.MustCompile(`(?i)\b(?:sessionid|session_id|session|sid|csrftoken|csrf_token|csrf|xsrf|connect\.sid|phpsessid|auth)\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// Birth-date keys and phrases with a full date value, including
	// multi-word month dates the generic token rule would only partly
	// redact: fecha_nacimiento: 15 de enero de 1990, born on January 15,
	// 1990, nacido el 15/01/1990, nascido em 15/01/1990. A non-date word
	// after "born on" ("born on Monday") is prose and stays.
	{regexp.MustCompile(`(?i)\b(` + dobKeyAlt + `|dob|nacido(?:\s+el)?|nascido(?:\s+em)?|nació(?:\s+el)?|nasceu(?:\s+em)?)\b\s*(?:[:=]\s*|\s+on\s+|\s+el\s+|\s+em\s+|\s+)` + dateValueAlt), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(born|nacido|nascido|nacimiento|nascimento)\s+(?:in|en|em)\s+(?:19|20)\d{2}\b`), `${1}=[REDACTADO]`},
	// Birthday keys in Spanish/Portuguese/English with a complete date
	// (four-digit year mandatory, see fullDateValueAlt): cumpleaños:
	// 15/01/1990, mi cumpleaños es el 15 de enero de 1990, aniversário
	// em 15 de janeiro de 1990, my birthday is January 15, 1990, and the
	// quoted/entity/escaped-JSON key forms. Between key and date a
	// parenthesis, bracket, hyphen or quote may wrap or separate them
	// (cumpleaños (15/01/1990), birthday [1990-01-15], aniversário -
	// 15/01/1990, birthday "1990-01-15", [birthday]: 1990-01-15), with
	// or without spaces. The connector chain (es el, é no dia, is on)
	// is optional; a party or company anniversary without a full date
	// is prose and stays ("birthday (party) tomorrow", "aniversário da
	// empresa", "cumpleaños (15 de enero)"). These keys stay out of
	// secretKeyAlt so "birthday party" is never a value.
	{regexp.MustCompile(`(?i)\b(cumpleaños|cumpleanos|aniversário|aniversario|birthday)(?:\b|_)(?:\\?["'”’»)\]}]|&(?:amp;)?(?:quot;|apos;)){0,2}\s*(?:[:=]\s*(?:[-–—]\s*)?|(?:\s+(?:es|é|is|on|el|em|en|no|dia))+\s+|\s*(?:[-–—]\s*)?)(?:(?:\\?["'“‘«(\[{]|&(?:amp;)?(?:quot;|apos;))\s*){0,2}` + fullDateValueAlt), `${1}=[REDACTADO]`},
	// Generic key/value secrets.
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `)\b\s*[:=]\s*["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(?:` + secretKeyAlt + `)["']?\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// dob is kept out of secretKeyAlt so "adobe" is not a sensitive key;
	// it only counts as a whole key name (dob=, "dob":, dob <date> below).
	{regexp.MustCompile(`(?i)["']dob["']\s*:\s*["'][^"']*["']`), `"[REDACTADO]"`},
	{regexp.MustCompile(`(?i)["']dob["']\s*:\s*[^\s,}\]]+`), `"[REDACTADO]"`},
	{regexp.MustCompile(`(?i)\b(dob)\b\s*[:=]\s*"(?:[^"\\]|\\.)*"`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b(dob)\b\s*[:=]\s*["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	// XML config pairs: <add key="api_key" value="..."/> and the reversed
	// attribute order. The key name decides, the value is the secret.
	{regexp.MustCompile(`(?i)(\bkey\s*=\s*["'][^"']*(?:` + secretKeyAlt + `|dob)[^"']*["']\s+value\s*=\s*)["'][^"']*["']`), `${1}"[REDACTADO]"`},
	{regexp.MustCompile(`(?i)(\bvalue\s*=\s*)["'][^"']*["'](\s+key\s*=\s*["'][^"']*(?:` + secretKeyAlt + `|dob)[^"']*["'])`), `${1}"[REDACTADO]"${2}`},
	// Sensitive identifiers: device_id=, workspace_id=, project-id:, deviceId=.
	{regexp.MustCompile(`(?i)\b[A-Za-z][A-Za-z0-9]*[_-]id\b\s*[:=]\s*"(?:[^"\\]|\\.)*"`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Za-z][A-Za-z0-9]*[_-]id\b\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*Id\b\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b(?:user|account|tenant|client|device|workspace|project|session|request)\s+id\b\s*[:=]\s*["']?[^\s"',;]+`), "[REDACTADO]"},
	// URL query/fragment parameters: OAuth callback ?code=, SAS
	// ?sv=...&sig=..., #access_token=, ?verification_code=. The sensitive
	// word must be a whole _/- segment (author=/keyboard=/codebase= stay),
	// plus the short SAS parameter names that carry no sensitive segment.
	{regexp.MustCompile(`(?i)([?&#](?:(?:[A-Za-z0-9]+[_-])*(?:key|token|secret|password|passwd|passphrase|pwd|auth|session|cookie|sid|signature|sig|code|credential|otp|jwt|assertion|samlresponse|dob|birth|nacimiento|nascimento|born|phone|telefone|celular|whatsapp)(?:[_-][A-Za-z0-9]+)*|sv|se|sp|st|spr|srt|ss|accessToken|refreshToken|idToken|apiKey|clientSecret|verificationCode)=)[^\s&]+`), `${1}[REDACTADO]`},
	// Windows registry paths, with or without the PowerShell provider colon.
	{regexp.MustCompile(`(?i)\b(?:HKLM|HKCU|HKCR|HKU|HKCC|HKEY_LOCAL_MACHINE|HKEY_CURRENT_USER|HKEY_CLASSES_ROOT|HKEY_USERS|HKEY_CURRENT_CONFIG):?[\\/][^\s"'<>|;,)]*`), "[REDACTADO]"},
	// Bare PII formats, with or without a key name. A bare UUID is NOT
	// redacted: project/run/step/decision ids are UUIDs and collapsing
	// them to [REDACTADO] would merge distinct identities. Only the keyed
	// form (uuid=..., {"uuid":"..."}) is credential/identity material.
	{regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\b\d{2}\.\d{3}\.\d{3}/\d{4}-\d{2}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\b\d{4}(?:[ -]\d{4}){3}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\b\d{4}[ -]\d{6}[ -]\d{5}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`), "[REDACTADO]"},
	// Uppercase env assignments only; case-insensitive would catch monkey=.
	{regexp.MustCompile(`(?-i)\b[A-Z][A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)\s*=\s*[^\s"',;]+`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)(?:^|[\s"'(])--?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|secret|password|passwd|auth|session|cookie)\s+[^\s"',;]+`), "[REDACTADO]"},
	// Known vendor token formats.
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}`), "sk-[REDACTADO]"},
	{regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{8,}`), "[REDACTADO]"},
	{regexp.MustCompile(`\bwhsec_[A-Za-z0-9_-]{8,}`), "whsec_[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b(?:bot)?\d{6,13}:[A-Za-z0-9_-]{30,}\b`), "[REDACTADO-TELEGRAM]"},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{10,}`), "gh_[REDACTADO]"},
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{10,}`), "glpat-[REDACTADO]"},
	{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{10,}`), "npm_[REDACTADO]"},
	{regexp.MustCompile(`\bhf_[A-Za-z0-9]{10,}`), "hf_[REDACTADO]"},
	{regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{8,}`), "xox-[REDACTADO]"},
	{regexp.MustCompile(`\bxapp-[A-Za-z0-9-]{10,}`), "xapp-[REDACTADO]"},
	{regexp.MustCompile(`\b(?:cus|sub|acct|pi|seti|pm|price|prod|evt)_[A-Za-z0-9]{8,}`), "[REDACTADO]"},
	{regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), "AIza[REDACTADO]"},
	{regexp.MustCompile(`\bya29\.[A-Za-z0-9_-]{10,}`), "ya29.[REDACTADO]"},
	{regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), "SG.[REDACTADO]"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTADO-JWT]"},
	{regexp.MustCompile(`\b(?:pypi-[A-Za-z0-9_-]{10,}|dop_v1_[A-Za-z0-9]{10,}|shpat_[A-Za-z0-9]{10,}|sq0atp-[A-Za-z0-9_-]{10,}|xai-[A-Za-z0-9_-]{10,})`), "[REDACTADO]"},
	// Emails, embedded URL credentials and filesystem paths.
	{regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`), "[REDACTADO]"},
	{regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`), `${1}[REDACTADO]@`},
	{regexp.MustCompile(`(?i)\bfile://[^\s"'<>|;,)]+`), "file://[REDACTADO]"},
	// Quoted paths, including spaces inside the quotes.
	{regexp.MustCompile(`"(?:~[A-Za-z0-9._-]*/|/|[A-Za-z]:[\\/]|\\\\|\.\.?[\\/]|\.(?:ssh|aws|kube|gnupg|docker|azure|config)[\\/]|(?:etc|var|home|Users|Windows)[\\/])[^"]*"`), `"[REDACTADO]"`},
	{regexp.MustCompile(`'(?:~[A-Za-z0-9._-]*/|/|[A-Za-z]:[\\/]|\\\\|\.\.?[\\/]|\.(?:ssh|aws|kube|gnupg|docker|azure|config)[\\/]|(?:etc|var|home|Users|Windows)[\\/])[^']*'`), `'[REDACTADO]'`},
	// Environment-variable paths: $HOME/.config/app/credentials,
	// ${HOME}/Documents/secret.txt, $env:APPDATA\app\config.json,
	// %USERPROFILE%\Documents\secret.txt, %LOCALAPPDATA%/Temp/x, and
	// chained variables (%HOMEDRIVE%%HOMEPATH%\secret.txt) or a variable
	// concatenated straight onto a file (%USERPROFILE%Documents\secret.txt).
	// The bare variable ($HOME, %USERPROFILE%, %HOMEDRIVE%%HOMEPATH%) is a
	// label, not a path, and stays.
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])\$env:[A-Za-z_][A-Za-z0-9_]*[\\/][^\s"'<>|;,)]*(?: [^\s"'<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'<>|;,)]*)*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:;-])\$(?:\{[A-Za-z_][A-Za-z0-9_]+\}|[A-Za-z_][A-Za-z0-9_]+)[\\/][^\s"'<>|;,)]*(?: [^\s"'<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'<>|;,)]*)*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:;-])%` + winEnvVarAlt + `%(?:%` + winEnvVarAlt + `%)*(?:[\\/]|[A-Za-z0-9._-]+[\\/]|[A-Za-z0-9._-]+\.[A-Za-z0-9]{1,8}\b)[^\s"'<>|;,)]*(?: [^\s"'<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'<>|;,)]*)*`), `${1}[REDACTADO]`},
	// UNC / Windows / absolute paths, consuming space-separated continuations
	// that still look like path segments (\\server\share\my documents\secret
	// file.txt, C:\Users\Alice\My Documents\secret.txt).
	{regexp.MustCompile(`\\\\[^\s\\"'<>|;,)]+(?:\\[^\s\\"'<>|;,)]+)+(?: [^\s"'<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'<>|;,)]*)*`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)\b[A-Za-z]:[\\/][^\s"'<>|;,)]*(?: [^\s"'<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'<>|;,)]*)*`), "[REDACTADO]"},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:;-])/(?:home|Users|etc|var|root|tmp|opt|srv|mnt|media|private|usr|proc|sys|boot|dev)/[^\s"'` + "`" + `<>|;,)]*(?: [^\s"'` + "`" + `<>|;,)]*(?:[\\/]|\.[A-Za-z0-9]{1,8}(?:\b|$))[^\s"'` + "`" + `<>|;,)]*)*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:-])/(?:[^/\s"'` + "`" + `<>|;,)])(?:[^\s"'` + "`" + `<>|;,)]*)`), `${1}[REDACTADO]`},
	// ~user/... and ~/... home paths.
	{regexp.MustCompile(`(^|[\s"'=(\[{,:;-])~[A-Za-z0-9._-]*[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(^|[\s"'=(\[{,:-])\.\.?[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	// Relative sensitive roots and dot-directories: etc/shadow, .ssh/id_rsa,
	// .kube/config, home/alice/private, Users/Alice/Documents.
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])(?:etc|var|proc|sys|boot|dev|root|usr|opt|srv|mnt|media|private|tmp)[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])(?:home|Users|Windows|Program Files)[\\/][^\s"'` + "`" + `<>|;,)]*(?:[\\/][^\s"'` + "`" + `<>|;,)]*)+`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])\.(?:ssh|aws|kube|gnupg|docker|azure|config|local|password-store)(?:[\\/][^\s"'` + "`" + `<>|;,)]*)?`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])\.git[\\/][^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])(?:kube|aws|ssh|gnupg|docker)[\\/]config\b[^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])(?:[A-Za-z0-9._-]+[\\/])+(?:shadow|passwd|id_(?:rsa|dsa|ecdsa|ed25519|xmss)(?:_sk)?|credentials(?:\.json)?|service[-_]?account[A-Za-z0-9._-]*\.json|firebase-adminsdk[A-Za-z0-9._-]*\.json|keyfile(?:\.json)?|\.env(?:\.[A-Za-z0-9_-]+)?)\b[^\s"'` + "`" + `<>|;,)]*`), `${1}[REDACTADO]`},
	// Credential-bearing file names wherever they appear:
	// service-account.json, firebase-adminsdk-*.json, app-credentials.json.
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9._-]*(?:service[-_]?account|firebase-adminsdk|credentials|private[-_]?key|keyfile)[A-Za-z0-9._-]*\.(?:json|ya?ml|toml|ini|txt)\b`), "[REDACTADO]"},
	// Sensitive file names/identifiers (keys, credentials, env files).
	{regexp.MustCompile(`(?i)(^|[\s"'=(\[{,:;-])(?:\.env(?:\.[A-Za-z0-9_-]+)?|\.netrc|\.npmrc|\.pypirc|\.git-credentials|master\.key|id_(?:rsa|dsa|ecdsa|ed25519|xmss)(?:_sk)?|authorized_keys|known_hosts|credentials(?:\.json)?)\b`), `${1}[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9_.-]+\.(?:pem|key|ppk|p12|pfx|keystore|jks|kdbx|ovpn|age|keytab|kirbi|ccache)\b`), "[REDACTADO]"},
}

// spaceSecretRe matches a secret key followed by a bare value with no
// separator: "api_key abc123", "Cookie sid=abc", "Authorization abc123".
var spaceSecretRe = regexp.MustCompile(`(?i)\b([A-Za-z0-9_]*(?:` + secretKeyAlt + `))\b[ \t]+["']?([^\s"',;]+)`)
var spaceIDRe = regexp.MustCompile(`(?i)\b([A-Za-z][A-Za-z0-9]*[_-]id)\b[ \t]+["']?([^\s"',;]+)`)
var spaceDOBRe = regexp.MustCompile(`(?i)\b(dob)\b[ \t]+["']?([^\s"',;]+)`)

// Words that legitimately follow a secret key name in prose ("password
// policy", "cookie consent", "auth flow", "token de acceso").
var secretProseWords = map[string]bool{
	"o": true, "or": true, "y": true, "and": true, "e": true, "para": true,
	"por": true, "en": true, "de": true, "del": true, "la": true, "el": true,
	"los": true, "las": true, "un": true, "una": true, "the": true, "a": true,
	"an": true, "of": true, "to": true, "for": true, "with": true, "con": true,
	"sin": true, "without": true, "vs": true, "versus": true, "que": true,
	"es": true, "se": true, "al": true, "como": true, "policy": true,
	"política": true, "politica": true, "consent": true, "consentimiento": true,
	"flow": true, "flujo": true, "required": true, "requerido": true,
	"requerida": true, "missing": true, "invalid": true, "inválido": true,
	"invalido": true, "expired": true, "expirado": true, "expirada": true,
	"rotation": true, "rotación": true, "rotacion": true, "management": true,
	"gestión": true, "gestion": true, "header": true, "headers": true,
	"field": true, "campo": true, "error": true, "failed": true, "falló": true,
	"fallo": true, "reset": true, "change": true, "cambio": true,
	"update": true, "question": true, "pregunta": true, "timeout": true,
	"handling": true, "storage": true, "based": true, "authentication": true,
	"authorization": true, "autenticación": true, "autorización": true,
	"is": true, "are": true, "was": true, "be": true, "in": true, "on": true,
	"at": true, "by": true, "from": true, "into": true, "not": true,
	"no": true, "sí": true, "si": true, "this": true, "that": true,
	"esto": true, "eso": true, "check": true, "validation": true,
	"verification": true, "verificación": true, "login": true, "logout": true,
	"screen": true, "page": true, "form": true, "input": true, "length": true,
	"strength": true, "manager": true, "vault": true, "store": true,
	// Collocations where the next word is itself a credential noun or a
	// topic noun, not a value: "auth token rotation policy", "bearer token
	// authentication", "session token handling", "cookie session
	// management", "token economy and auth standards". The overlapping
	// scan below still redacts a real value after the collocation
	// ("auth token abc123" -> the token key redacts abc123).
	"token": true, "session": true, "cookie": true, "auth": true,
	"bearer": true, "credential": true, "credentials": true, "password": true,
	"secret": true, "key": true, "economy": true, "economics": true,
	"standards": true, "standard": true, "protocol": true, "protocols": true,
	"mechanism": true, "mechanisms": true, "scheme": true, "schemes": true,
	"method": true, "methods": true, "type": true, "types": true,
	"format": true, "formats": true, "settings": true, "setting": true,
	"configuration": true, "config": true, "options": true, "option": true,
	"requirements": true, "requirement": true, "rules": true, "rule": true,
	"guidelines": true, "guideline": true, "best": true, "practices": true,
	"practice": true, "security": true, "safety": true, "protection": true,
	"encryption": true, "hashing": true, "expiration": true, "expiry": true,
	"lifetime": true, "refresh": true, "revocation": true, "issuance": true,
	"generation": true, "creation": true, "usage": true, "use": true,
	"access": true, "control": true, "provider": true, "providers": true,
	"service": true, "services": true, "system": true, "systems": true,
	"module": true, "modules": true, "feature": true, "features": true,
	"support": true, "integration": true, "implementation": true,
	"design": true, "architecture": true, "workflow": true, "process": true,
	"procedure": true, "procedures": true, "compliance": true, "audit": true,
	"logging": true, "monitoring": true, "analytics": true, "metrics": true,
	"count": true, "limit": true, "limits": true, "quota": true,
	"budget": true, "cost": true, "costs": true, "pricing": true,
	"market": true, "trading": true, "exchange": true, "wallet": true,
	"balance": true, "supply": true, "demand": true, "value": true,
	"values": true, "price": true, "prices": true, "schedule": true,
	"banner": true, "dialog": true, "notice": true, "preferences": true,
	"preference": true, "category": true, "categories": true, "domain": true,
	"path": true, "name": true, "names": true, "identifier": true,
	"identifiers": true, "complexity": true, "recovery": true,
	"enrollment": true, "registration": true, "manejo": true,
	"administración": true, "administracion": true, "configuración": true,
	"configuracion": true, "ajustes": true, "opciones": true,
	"requisitos": true, "normas": true, "estándar": true, "estandar": true,
	"economía": true, "economia": true, "mercado": true, "precio": true,
	"valor": true, "uso": true, "acceso": true, "proveedor": true,
	"servicio": true, "sistema": true, "módulo": true, "modulo": true,
	"función": true, "funcion": true, "soporte": true, "integración": true,
	"integracion": true, "diseño": true, "diseno": true, "arquitectura": true,
	"proceso": true, "procedimiento": true, "cumplimiento": true,
	"auditoría": true, "auditoria": true, "registro": true, "monitoreo": true,
	"métricas": true, "metricas": true, "límite": true, "limite": true,
	"cuota": true, "presupuesto": true, "costo": true, "cartera": true,
	"saldo": true, "oferta": true, "demanda": true, "validación": true,
	"validacion": true, "recuperación": true, "recuperacion": true,
	"inscripción": true, "inscripcion": true, "complejidad": true,
	"longitud": true, "formato": true, "tipo": true, "método": true,
	"metodo": true, "esquema": true, "mecanismo": true, "protocolo": true,
	"seguridad": true, "protección": true, "proteccion": true,
	"cifrado": true, "expiración": true, "expiracion": true,
	"vencimiento": true, "renovación": true, "renovacion": true,
	"revocación": true, "revocacion": true, "emisión": true, "emision": true,
	"generación": true, "generacion": true, "creación": true, "creacion": true,
	"nombre": true, "identificador": true, "dominio": true, "ruta": true,
	"categoría": true, "categoria": true, "preferencias": true,
	"aviso": true, "diálogo": true, "dialogo": true, "uniqueness": true, "masking": true, "masked": true,
	"redaction": true, "privacy": true, "visibility": true, "lookup": true,
	"availability": true, "normalization": true, "sesión": true,
	"sesion": true,
	// Topic nouns after a credential/identity noun: "ssh key
	// authentication guide", "passport renewal appointment",
	// "passport appointment tomorrow", "dob verification process".
	"guide": true, "tutorial": true, "manual": true, "documentation": true,
	"docs": true, "handbook": true, "reference": true, "overview": true,
	"introduction": true, "basics": true, "fundamentals": true,
	"explained": true, "example": true, "examples": true,
	"checklist": true, "instructions": true, "instruction": true,
	"renewal": true, "appointment": true, "application": true,
	"office": true, "photo": true, "photos": true, "validity": true,
	"cita":      true,
	"solicitud": true, "trámite": true, "tramite": true,
	// Birth prose: "born yesterday", "newborn baby care", "data de
	// nascimento é obrigatória". A date after the key still redacts via
	// the date-value rule above, before this space pass runs.
	"yesterday": true, "today": true, "tomorrow": true, "here": true,
	"there": true, "again": true, "free": true, "ready": true,
	"baby": true, "babies": true, "screening": true, "ayer": true,
	"hoy": true, "mañana": true, "aquí": true, "aqui": true,
	"allí": true, "alli": true, "ontem": true, "hoje": true,
	"amanhã": true, "é": true, "são": true, "foi": true,
	"prematuro": true, "natural": true,
}

// redactSpaceSeparated applies one key<space>value pattern with an
// overlapping scan: when the value is a prose word ("auth token ...") only
// the key is consumed, so the prose word can itself be the key that redacts
// a following real value ("auth token abc123" -> "auth token=[REDACTADO]").
// A plain ReplaceAll would consume "auth token" and never see "token abc123".
func redactSpaceSeparated(s string, re *regexp.Regexp) string {
	var out strings.Builder
	pos := 0
	for pos < len(s) {
		loc := re.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		matchStart, matchEnd := pos+loc[0], pos+loc[1]
		keyStart, keyEnd := pos+loc[2], pos+loc[3]
		value := s[pos+loc[4] : pos+loc[5]]
		trimmed := strings.Trim(value, `"'.,;:!?()[]{}`)
		if secretProseWords[strings.ToLower(trimmed)] {
			out.WriteString(s[pos:keyEnd])
			pos = keyEnd
			continue
		}
		// "Cookie sid=abc": the value itself is a name=value pair; either way
		// the whole tail is credential material.
		out.WriteString(s[pos:matchStart])
		out.WriteString(s[keyStart:keyEnd])
		out.WriteString("=[REDACTADO]")
		pos = matchEnd
	}
	out.WriteString(s[pos:])
	return out.String()
}

func redactSpaceSeparatedSecrets(s string) string {
	s = redactSpaceSeparated(s, spaceIDRe)
	s = redactSpaceSeparated(s, spaceDOBRe)
	return redactSpaceSeparated(s, spaceSecretRe)
}

var sensitiveJSONKeyRe = regexp.MustCompile(`(?i)(?:` + secretKeyAlt + `|[_-]id|Id|user|account|tenant|^dob$)`)

// redactEscapedJSONSecrets handles JSON nested inside a JSON string, where
// every quote is backslash-escaped: {\"password\":\"...\"}. It decodes one
// escaping level while scanning, so an inner escaped quote in the value
// ({\"password\":\"a\\\"b\"}) does not end the value early and leak the tail.
func redactEscapedJSONSecrets(s string) string {
	if !strings.Contains(s, `\"`) && !strings.Contains(s, `\'`) {
		return s
	}
	var out strings.Builder
	pos := 0
	for pos < len(s) {
		// Find the next escaped quote that could open a key.
		start := -1
		var quote byte
		for i := pos; i+1 < len(s); i++ {
			if s[i] == '\\' && (s[i+1] == '"' || s[i+1] == '\'') {
				start, quote = i, s[i+1]
				break
			}
		}
		if start < 0 {
			break
		}
		// Parse the key: decoded chars until the closing escaped quote.
		keyEnd := -1
		var key strings.Builder
		for i := start + 2; i < len(s); {
			if s[i] == '\\' && i+1 < len(s) {
				if s[i+1] == quote {
					keyEnd = i + 2
					break
				}
				key.WriteByte(s[i+1])
				i += 2
				continue
			}
			if s[i] == '\n' || s[i] == '{' || s[i] == '}' {
				break
			}
			key.WriteByte(s[i])
			i++
		}
		if keyEnd < 0 || key.Len() == 0 || key.Len() > 128 || !sensitiveJSONKeyRe.MatchString(key.String()) {
			out.WriteString(s[pos : start+2])
			pos = start + 2
			continue
		}
		// Expect ':' (possibly escaped) then a value.
		i := keyEnd
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i+1 < len(s) && s[i] == '\\' && s[i+1] == ':' {
			i += 2
		} else if i < len(s) && s[i] == ':' {
			i++
		} else {
			out.WriteString(s[pos:keyEnd])
			pos = keyEnd
			continue
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		end := -1
		if i+1 < len(s) && s[i] == '\\' && (s[i+1] == '"' || s[i+1] == '\'') {
			// Quoted value: decode one level; a decoded quote only closes
			// the value when it is not itself inner-escaped.
			valueQuote := s[i+1]
			innerEscaped := false
			for j := i + 2; j < len(s); {
				var decoded byte
				width := 1
				if s[j] == '\\' && j+1 < len(s) {
					decoded, width = s[j+1], 2
				} else {
					decoded = s[j]
				}
				if decoded == valueQuote && !innerEscaped && width == 2 {
					end = j + 2
					break
				}
				if decoded == '\n' {
					break
				}
				innerEscaped = decoded == '\\' && !innerEscaped
				j += width
			}
		} else {
			// Bare value: {\"auth\":123}
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n,}]", rune(s[j])) {
				j++
			}
			if j > i {
				end = j
			}
		}
		if end < 0 {
			out.WriteString(s[pos:keyEnd])
			pos = keyEnd
			continue
		}
		out.WriteString(s[pos:start])
		out.WriteString(`"[REDACTADO]"`)
		pos = end
	}
	out.WriteString(s[pos:])
	return out.String()
}

// Entity-encoded JSON secrets: &quot;password&quot;:&quot;...&quot;,
// &#34;password&#34;, &#x22;api_key&#x22;, &apos;password&apos;, including
// double-encoded &amp;quot; and an entity-encoded separator (&#58;).
// The key decides, as with plain JSON; &quot;title&quot;:&quot;hola&quot;
// and a lone &quot;password&quot; in prose stay.
const entityQuoteAlt = `&(?:amp;)?(?:quot;|apos;|#0*34;|#x0*22;|#0*39;|#x0*27;)`
const entitySepAlt = `(?:[:=]|&(?:amp;)?(?:colon;|#0*58;|#x0*3a;|#0*61;|#x0*3d;))`
const entityValueAlt = `(?:[^&\r\n]|&(?:amp;)?[A-Za-z#][^;\s\r\n]{0,12};|&)*?`

var entityJSONRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// Quoted value, possibly a phrase with spaces.
	{regexp.MustCompile(`(?i)` + entityQuoteAlt + `[^&\r\n]*?(?:` + secretKeyAlt + `|[_-]id|Id|user|account|tenant|dob)[^&\r\n]*?` + entityQuoteAlt + `\s*` + entitySepAlt + `\s*` + entityQuoteAlt + entityValueAlt + entityQuoteAlt), `"[REDACTADO]"`},
	// Unterminated quoted value: redact to the end of the line rather
	// than leak the tail of a phrase.
	{regexp.MustCompile(`(?im)` + entityQuoteAlt + `[^&\r\n]*?(?:` + secretKeyAlt + `|[_-]id|Id|user|account|tenant|dob)[^&\r\n]*?` + entityQuoteAlt + `\s*` + entitySepAlt + `\s*` + entityQuoteAlt + `[^\r\n]*$`), `"[REDACTADO]"`},
	// Bare value: &quot;password&quot;:123456.
	{regexp.MustCompile(`(?i)` + entityQuoteAlt + `[^&\r\n]*?(?:` + secretKeyAlt + `|[_-]id|Id|user|account|tenant|dob)[^&\r\n]*?` + entityQuoteAlt + `\s*` + entitySepAlt + `\s*[^\s,}\]]+`), `"[REDACTADO]"`},
	// Plain key with an entity-quoted phrase value:
	// password:&quot;correct horse battery&quot;.
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `|dob)\b\s*[:=]\s*` + entityQuoteAlt + entityValueAlt + entityQuoteAlt), `${1}=[REDACTADO]`},
}

func redactEntityJSONSecrets(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	out := s
	for _, rule := range entityJSONRules {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	return out
}

var (
	// Double-encoded separators: %2522 -> %22, %253D -> %3D, so the
	// percent rules below see the single-encoded form.
	doubleEncodedSepRe = regexp.MustCompile(`(?i)%25(22|27|3a|3d|26|3f)`)
	percentAlnumRe     = regexp.MustCompile(`%([0-9A-Fa-f]{2})`)
)

var percentRedactionRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// %22password%22%3A%22...%22 (value may contain other %XX escapes).
	{regexp.MustCompile(`(?i)%22[^%\s]*?(?:` + secretKeyAlt + `|[_-]id|user|account|tenant)[^%\s]*?%22\s*(?:%3a|:)\s*%22(?:[^%]|%[^2]|%2[^2])*%22`), "[REDACTADO]"},
	{regexp.MustCompile(`(?i)%27[^%\s]*?(?:` + secretKeyAlt + `|[_-]id|user|account|tenant)[^%\s]*?%27\s*(?:%3a|:)\s*%27(?:[^%]|%[^2]|%2[^7])*%27`), "[REDACTADO]"},
	// password%3D..., token%3A..., code%3D... (encoded separator).
	{regexp.MustCompile(`(?i)\b(` + secretKeyAlt + `|code|sig|dob)\b(?:%3d|%3a)["']?[^\s"',;]+`), `${1}=[REDACTADO]`},
	{regexp.MustCompile(`(?i)\b[A-Za-z0-9]+(?:[-_][A-Za-z0-9]+)*[-_](?:key|token|secret|password|passwd|passphrase|pwd|auth|credential|signature)(?:%3d|%3a)["']?[^\s"',;]+`), "[REDACTADO]"},
}

func redactPercentEncodedSecrets(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	out := s
	for range 2 {
		out = doubleEncodedSepRe.ReplaceAllString(out, "%$1")
	}
	// Decode percent-escapes of plain key characters so pass%77ord= and
	// %70assword= become recognizable keys. Separators (%3D, %26, %2F)
	// stay encoded for the rules below / the query rule.
	out = percentAlnumRe.ReplaceAllStringFunc(out, func(m string) string {
		var v int
		for _, c := range m[1:] {
			v *= 16
			switch {
			case c >= '0' && c <= '9':
				v += int(c - '0')
			case c >= 'a' && c <= 'f':
				v += int(c-'a') + 10
			default:
				v += int(c-'A') + 10
			}
		}
		if v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z' || v >= '0' && v <= '9' ||
			v == '_' || v == '-' || v == '.' || v == '~' {
			return string(rune(v))
		}
		return m
	})
	for _, rule := range percentRedactionRules {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	return out
}

// Unicode-escaped JSON secrets: {\u0022password\u0022:\u0022...\u0022},
// including an escaped key character (\u0070assword) or separator
// (password\u003d...). Only escapes of structural characters (quotes,
// colon, equals) and plain key characters are decoded, so the JSON and
// generic rules below decide as usual and an innocent escape such as
// \u00e9 (é) survives untouched. A double-escaped \\u0022 decodes to
// \" and is then handled by the escaped-JSON pass.
var unicodeEscapeRe = regexp.MustCompile(`\\[uU]([0-9A-Fa-f]{4})`)

func redactUnicodeEscapedSecrets(s string) string {
	if !strings.Contains(s, `\u`) && !strings.Contains(s, `\U`) {
		return s
	}
	return unicodeEscapeRe.ReplaceAllStringFunc(s, func(m string) string {
		v := 0
		for _, c := range m[2:] {
			v *= 16
			switch {
			case c >= '0' && c <= '9':
				v += int(c - '0')
			case c >= 'a' && c <= 'f':
				v += int(c-'a') + 10
			default:
				v += int(c-'A') + 10
			}
		}
		if v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z' || v >= '0' && v <= '9' ||
			v == '_' || v == '-' || v == '.' || v == '"' || v == '\'' ||
			v == ':' || v == '=' {
			return string(rune(v))
		}
		return m
	})
}

var cardCandidateRe = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)

// redactCardNumbers redacts bare card numbers that pass the Luhn check
// (13-19 digits, optionally grouped with spaces/hyphens). Keyed forms
// (card_number=...) are already caught even when not Luhn-valid. An
// ISBN-13 is not a card: 13 digits under the 978/979 book prefix with a
// valid ISBN check digit survive even when they also pass Luhn by
// chance (9780000000040), labelled or not.
func redactCardNumbers(s string) string {
	return cardCandidateRe.ReplaceAllStringFunc(s, func(m string) string {
		digits := 0
		sum := 0
		alt := false
		compact := make([]byte, 0, len(m))
		for i := 0; i < len(m); i++ {
			if m[i] >= '0' && m[i] <= '9' {
				compact = append(compact, m[i])
			}
		}
		if len(compact) == 13 &&
			(string(compact[:3]) == "978" || string(compact[:3]) == "979") {
			isbnSum := 0
			for i, c := range compact {
				if i%2 == 0 {
					isbnSum += int(c - '0')
				} else {
					isbnSum += 3 * int(c-'0')
				}
			}
			if isbnSum%10 == 0 {
				return m
			}
		}
		for i := len(m) - 1; i >= 0; i-- {
			c := m[i]
			if c < '0' || c > '9' {
				continue
			}
			digits++
			d := int(c - '0')
			if alt {
				d *= 2
				if d > 9 {
					d -= 9
				}
			}
			sum += d
			alt = !alt
		}
		if digits >= 13 && digits <= 19 && sum%10 == 0 {
			return "[REDACTADO]"
		}
		return m
	})
}

var authSchemeRe = regexp.MustCompile(`(?i)\b(bearer|basic|digest|negotiate|ntlm)[ \t]+["']?([A-Za-z0-9._~+/=-]+)`)

// redactAuthSchemes redacts "Bearer <value>" while preserving prose
// collocations ("bearer token authentication", "basic authentication").
// The overlapping scan still redacts a real value after the collocation:
// "bearer token abc123" -> the token key redacts abc123 in the space pass.
func redactAuthSchemes(s string) string {
	var out strings.Builder
	pos := 0
	for pos < len(s) {
		loc := authSchemeRe.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		schemeEnd := pos + loc[3]
		value := s[pos+loc[4] : pos+loc[5]]
		if secretProseWords[strings.ToLower(strings.Trim(value, `"'.,;:!?()[]{}`))] {
			out.WriteString(s[pos:schemeEnd])
			pos = schemeEnd
			continue
		}
		out.WriteString(s[pos : pos+loc[4]])
		out.WriteString("[REDACTADO]")
		pos = pos + loc[5]
	}
	out.WriteString(s[pos:])
	return out.String()
}

// --- XML secret elements -----------------------------------------------------
//
// <password>xmlsecret1</password> and siblings (<token>, <api-key>,
// <db-secret>, <accessToken>, <ns:credential>, entity-encoded
// &lt;auth&gt;...&lt;/auth&gt;). The tag name decides: a secret word as a
// whole _/- segment or a camelCase suffix. "author"/"tokenizer" elements
// are prose and stay. Attributes of a secret element are dropped too
// (<password hint="...">, <token value="..."/>).

var xmlSecretTagRe = regexp.MustCompile(`(?i)^(?:[A-Za-z][A-Za-z0-9]*[-_])*(?:` + secretKeyAlt + `|dob)(?:[-_][A-Za-z0-9]+)*$|^[A-Za-z][A-Za-z0-9]*(?:Password|Passwd|Passphrase|Token|Secret|Credential|Credentials|Auth|ApiKey|APIKey|PrivateKey|ClientSecret|Username|BirthDate|DateOfBirth|FechaNacimiento|DataNascimento|Nacimiento|Nascimento|Born)$`)

var (
	xmlOpenTagRe     = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9._-]*(?::[A-Za-z][A-Za-z0-9._-]*)?)(\s[^<>]*)?(/?)>`)
	xmlEntityOpenRe  = regexp.MustCompile(`(?i)&lt;([A-Za-z][A-Za-z0-9._-]*(?::[A-Za-z][A-Za-z0-9._-]*)?)(\s[^<>]*?)?(&gt;|>)`)
	xmlEntityCloseRe = regexp.MustCompile(`(?i)&lt;/([A-Za-z][A-Za-z0-9._-]*(?::[A-Za-z][A-Za-z0-9._-]*)?)\s*&gt;`)
)

func xmlLocalTag(tag string) string {
	if i := strings.LastIndex(tag, ":"); i >= 0 {
		return tag[i+1:]
	}
	return tag
}

// redactXMLSecrets scans opening tags one by one instead of matching whole
// elements, so a non-secret wrapper (<config><password>..</password>
// </config>) never swallows the secret element inside it.
func redactXMLSecrets(s string) string {
	if !strings.Contains(s, "<") && !strings.Contains(strings.ToLower(s), "&lt;") {
		return s
	}
	var out strings.Builder
	pos := 0
	for pos < len(s) {
		loc := xmlOpenTagRe.FindStringSubmatchIndex(s[pos:])
		eloc := xmlEntityOpenRe.FindStringSubmatchIndex(s[pos:])
		entity := false
		if eloc != nil && (loc == nil || eloc[0] < loc[0]) {
			loc, entity = eloc, true
		}
		if loc == nil {
			break
		}
		start, end := pos+loc[0], pos+loc[1]
		tag := s[pos+loc[2] : pos+loc[3]]
		if !xmlSecretTagRe.MatchString(xmlLocalTag(tag)) {
			out.WriteString(s[pos:end])
			pos = end
			continue
		}
		attrs := ""
		if loc[4] >= 0 {
			attrs = s[pos+loc[4] : pos+loc[5]]
		}
		selfClosing := strings.HasSuffix(strings.TrimSpace(attrs), "/") ||
			(loc[6] >= 0 && s[pos+loc[6]:pos+loc[7]] == "/")
		out.WriteString(s[pos:start])
		if selfClosing {
			if entity {
				out.WriteString("&lt;" + tag + "/&gt;")
			} else {
				out.WriteString("<" + tag + "/>")
			}
			pos = end
			continue
		}
		if entity {
			out.WriteString("&lt;" + tag + "&gt;")
		} else {
			out.WriteString("<" + tag + ">")
		}
		// Find the matching close tag (case-insensitive); without one the
		// content runs to the next tag or line end (truncated element).
		rest := s[end:]
		closeStart, closeEnd := -1, -1
		if entity {
			for _, m := range xmlEntityCloseRe.FindAllStringSubmatchIndex(rest, -1) {
				if strings.EqualFold(rest[m[2]:m[3]], tag) {
					closeStart, closeEnd = m[0], m[1]
					break
				}
			}
		} else {
			lowerRest := strings.ToLower(rest)
			needle := "</" + strings.ToLower(tag)
			for search := 0; ; {
				i := strings.Index(lowerRest[search:], needle)
				if i < 0 {
					break
				}
				i += search
				after := i + len(needle)
				j := after
				for j < len(rest) && (rest[j] == ' ' || rest[j] == '\t') {
					j++
				}
				if j < len(rest) && rest[j] == '>' {
					closeStart, closeEnd = i, j+1
					break
				}
				search = after
			}
		}
		out.WriteString("[REDACTADO]")
		if closeStart >= 0 {
			if entity {
				out.WriteString("&lt;/" + tag + "&gt;")
			} else {
				out.WriteString("</" + tag + ">")
			}
			pos = end + closeEnd
			continue
		}
		// Unclosed: redact the content up to the next tag/line break.
		cut := len(rest)
		for i := 0; i < len(rest); i++ {
			if rest[i] == '<' || rest[i] == '\n' {
				cut = i
				break
			}
			if entity && strings.HasPrefix(strings.ToLower(rest[i:]), "&lt;") {
				cut = i
				break
			}
		}
		pos = end + cut
	}
	out.WriteString(s[pos:])
	return out.String()
}

// --- IBAN --------------------------------------------------------------------
//
// Bare IBANs, electronic (DE89370400440532013000) and grouped with
// spaces, tabs, non-breaking spaces, double spaces, hyphens, dots,
// slashes or underscores (DE89 3704 0044 0532 0130 00,
// DE89.3704.0044.0532.0130.00, DE89/3704/0044/0532/0130/00,
// DE89_3704_0044_0532_0130_00). The gate
// is structure, not the checksum: a known country code at exactly that
// country's IBAN length is account PII even when a digit was mistyped
// and mod-97 fails (ES92 2100 0418 4502 0005 1332, the reported BR97
// 0036 0305 0000 1000 9795 4931 4), so it is redacted whole instead of
// leaving the head and tail around a partially redacted middle. An
// unknown country code still needs valid mod-97 check digits and total
// length 15-34, so ordinary alphanumeric ids survive ("version AB12
// 3456 7890 1234 build"). After an iban key (IBAN: ..., iban=...,
// iban ...) the whole candidate is redacted whatever its checksum or
// country: the key already says what the value is, and redacting only
// its first group would leak the rest.

// ibanSepAlt separates IBAN groups: a run of whitespace (spaces, tabs,
// non-breaking spaces, a line wrap; double space included), or one
// hyphen/dot/slash/underscore.
const ibanSepAlt = `(?:[ \t\r\n\x{00A0}\x{202F}]+|[-./_])`

const ibanCandidateAlt = `[A-Za-z]{2}\d{2}(?:` + ibanSepAlt + `?[A-Za-z0-9]{4}){2,7}(?:` + ibanSepAlt + `?[A-Za-z0-9]{1,3})?`

var ibanCandidateRe = regexp.MustCompile(`\b` + ibanCandidateAlt)

// Keyed IBAN: IBAN: <candidate>, iban=<candidate>, iban <candidate>,
// with an optional quoted key/value. The candidate is captured whole so
// a bad checksum cannot leak its tail groups.
var ibanKeyedRe = regexp.MustCompile(`(?i)\b(iban)(?:["']?[ \t\r\n\x{00A0}]*[:=][ \t\r\n\x{00A0}]*["']?|[ \t\x{00A0}]+)(` + ibanCandidateAlt + `)`)

var ibanCountryLengths = map[string]int{
	"AD": 24, "AE": 23, "AT": 20, "BE": 16, "BH": 22, "BR": 29,
	"CH": 21, "CZ": 24, "DE": 22, "DK": 18, "EG": 29, "ES": 24,
	"FI": 18, "FR": 27, "GB": 22, "GR": 27, "HU": 28, "IE": 22,
	"IL": 23, "IT": 27, "KW": 30, "LI": 21, "LU": 20, "MC": 27,
	"MT": 31, "MU": 30, "NL": 18, "NO": 15, "PL": 28, "PT": 25,
	"QA": 29, "SA": 24, "SE": 24, "SK": 24, "SM": 27, "TR": 26,
}

// plausibleIBAN reports whether a compact (separator-free, uppercase)
// candidate is IBAN-shaped enough to redact bare: known country at its
// exact length (checksum not required, see above), or any country with
// valid mod-97 check digits at length 15-34.
func plausibleIBAN(compact string) bool {
	if len(compact) < 15 || len(compact) > 34 {
		return false
	}
	if want, ok := ibanCountryLengths[compact[:2]]; ok {
		return len(compact) == want
	}
	// mod-97 over the rearranged number, letters expanded A=10..Z=35.
	rem := 0
	rearranged := compact[4:] + compact[:4]
	for i := 0; i < len(rearranged); i++ {
		c := rearranged[i]
		switch {
		case c >= '0' && c <= '9':
			rem = (rem*10 + int(c-'0')) % 97
		case c >= 'A' && c <= 'Z':
			v := int(c-'A') + 10
			rem = (rem*10 + v/10) % 97
			rem = (rem*10 + v%10) % 97
		default:
			return false
		}
	}
	return rem == 1
}

func compactIBAN(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteByte(c - 'a' + 'A')
		case c >= 'A' && c <= 'Z' || c >= '0' && c <= '9':
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ibanRedactLen returns how many bytes of a candidate to redact. The
// candidate may have swallowed a trailing 4-char word ("BE68 5390 0754
// 7034 bank"): try prefixes from longest to shortest, cutting at group
// separators (or by length when unspaced), and take the longest one
// that is plausible. A keyed candidate with no plausible prefix is
// still redacted whole; a bare one is left alone.
func ibanRedactLen(match string, keyed bool) int {
	for cut := len(match); cut >= 15; {
		if plausibleIBAN(compactIBAN(match[:cut])) {
			return cut
		}
		if i := strings.LastIndexAny(match[:cut], " \t\r\n\u00a0\u202f-./_"); i > 0 {
			cut = i
		} else {
			cut--
		}
	}
	if keyed {
		return len(match)
	}
	return 0
}

func redactIBANs(s string) string {
	// Keyed forms first, so a bad-checksum value is taken whole before
	// the bare pass (or the generic key rules) can redact only part.
	s = ibanKeyedRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := ibanKeyedRe.FindStringSubmatch(m)
		candidate := parts[2]
		n := ibanRedactLen(candidate, true)
		return parts[1] + "=[REDACTADO]" + candidate[n:]
	})
	locs := ibanCandidateRe.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var out strings.Builder
	pos := 0
	for _, loc := range locs {
		if loc[0] < pos {
			continue
		}
		best := ibanRedactLen(s[loc[0]:loc[1]], false)
		if best == 0 {
			continue
		}
		out.WriteString(s[pos:loc[0]])
		out.WriteString("[REDACTADO]")
		pos = loc[0] + best
	}
	out.WriteString(s[pos:])
	return out.String()
}

// --- phone numbers -----------------------------------------------------------
//
// Formatted phone numbers only: international (+55 51 99999-8888,
// +1 415 555 0132, bare +551999998888), Brazilian ((51) 99999-8888,
// 51 3333-4444, bare mobile 99999-8888), US ((415) 555-0132) and any
// 8-15 digit sequence after a phone word (telefone: 51999998888). Short
// legitimate numbers (ports, years, codes, dates, versions) never match:
// every pattern needs the grouping, the + or the phone context. That
// includes the 9-digit Brazilian mobile written without its hyphen
// ((51)999998888, 51 999998888) or with the leading 9 split off
// (51 9 9999-8888), and the one-digit mobile prefix in international
// form (+55 51 9 9999-8888, +54 9 11 1234-5678, +52 1 55 1234 5678):
// the single digit only counts when a subscriber group follows it, so
// "+54 9 11 manzanas" and a bare order number stay. Dots separate the
// Brazilian groups too ((51) 99999.8888, 51.99999.8888, (51)
// 3333.4444, bare 99999.8888), and a phone word takes a parenthesized
// area code (telefone: (51) 99999.8888).

var (
	phoneIntlBareRe    = regexp.MustCompile(`\+\d{8,15}\b`)
	phoneIntlGroupedRe = regexp.MustCompile(`\+\d{1,3}(?:[ .-](?:\(?\d{2,11}\)?|[19][ .-]\d{2,11}\)?)){1,5}(?:[ .-]\d{4})?`)
	phoneIntl00Re      = regexp.MustCompile(`\b00\d{1,3}(?:[ .-](?:\(?\d{2,11}\)?|[19][ .-]\d{2,11}\)?)){1,5}(?:[ .-]\d{4})?`)
	phoneBRTollFreeRe  = regexp.MustCompile(`\b0(?:800|300|500|900)[ .-]\d{3,4}[ .-]\d{4}\b`)
	phoneWhatsAppRe    = regexp.MustCompile(`(?i)\bwa\.me/\+?\d{8,15}\b`)
	phoneBRRe          = regexp.MustCompile(`(?:\(\d{2}\)(?:\s|[ .-])?|\b\d{2}[ .-])(?:9[ .-]?\d{4}[- .]?\d{4}|[2-5]\d{3}[- .]\d{4})\b`)
	phoneBRMobileRe    = regexp.MustCompile(`\b9(?:\d{4}[- .]\d{4}|[ .-]\d{4}[- .]\d{4})\b`)
	phoneUSRe          = regexp.MustCompile(`(?:\(\d{3}\)\s?|\b\d{3}[-. ])\d{3}[-. ]\d{4}\b`)
	phoneContextRe     = regexp.MustCompile(`(?i)\b(phone|telefone|teléfono|telefono|celular|whatsapp|mobile|fone|tel|contato|contacto)\b((?:\s+(?:number|número|numero|de))?\s*[:=]?\s*)(\+?\(?\d[\d\s().-]{5,}\d)`)
)

func countDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

// redactGroupedPhone redacts grouped international numbers, trimming
// trailing groups when the greedy match swallowed a following number
// ("+55 51 99999-8888 (51) 99999-8888", "+55 51 99999-8888 2026") so the
// digit-count validation does not reject the whole match and leak it.
func redactGroupedPhone(s string, re *regexp.Regexp, minDigits, maxDigits int) string {
	return re.ReplaceAllStringFunc(s, func(m string) string {
		fallback := 0
		for cut := len(m); cut > 0; {
			if n := countDigits(m[:cut]); n >= minDigits && n <= maxDigits {
				// Prefer a prefix ending in a subscriber group over one
				// ending in a 1-2 digit area/mobile code swallowed from
				// the next number ("+55 51 99999-8888 (51) ..."): the
				// remainder then still forms that next number and falls
				// below.
				lastSeg := m[:cut]
				if i := strings.LastIndexAny(lastSeg, " .-("); i >= 0 {
					lastSeg = lastSeg[i+1:]
				}
				if n := countDigits(lastSeg); n != 1 && n != 2 {
					return "[REDACTADO]" + m[cut:]
				}
				if fallback == 0 {
					fallback = cut
				}
			}
			i := strings.LastIndexAny(m[:cut], " .-(")
			if i <= 0 {
				break
			}
			cut = i
		}
		if fallback > 0 {
			return "[REDACTADO]" + m[fallback:]
		}
		return m
	})
}

func redactPhones(s string) string {
	s = phoneIntlBareRe.ReplaceAllString(s, "[REDACTADO]")
	s = redactGroupedPhone(s, phoneIntlGroupedRe, 8, 15)
	s = redactGroupedPhone(s, phoneIntl00Re, 10, 17)
	s = phoneBRTollFreeRe.ReplaceAllString(s, "[REDACTADO]")
	s = phoneWhatsAppRe.ReplaceAllString(s, "[REDACTADO]")
	s = phoneBRRe.ReplaceAllString(s, "[REDACTADO]")
	s = phoneUSRe.ReplaceAllString(s, "[REDACTADO]")
	s = phoneBRMobileRe.ReplaceAllString(s, "[REDACTADO]")
	s = phoneContextRe.ReplaceAllStringFunc(s, func(m string) string {
		parts := phoneContextRe.FindStringSubmatch(m)
		num := parts[3]
		for countDigits(num) > 15 {
			i := strings.LastIndexAny(num, " .-(")
			if i <= 0 {
				return m
			}
			num = num[:i]
		}
		if n := countDigits(num); n >= 8 && n <= 15 {
			return parts[1] + parts[2] + "[REDACTADO]" + parts[3][len(num):]
		}
		return m
	})
	return s
}

// RedactJevSecrets removes known secret/token/credential formats and sensitive
// paths/emails. Used for tightly constrained fields and as the first pass.
func RedactJevSecrets(s string) string {
	out := redactUnicodeEscapedSecrets(s)
	out = redactPercentEncodedSecrets(out)
	out = redactEscapedJSONSecrets(out)
	out = redactEntityJSONSecrets(out)
	out = redactXMLSecrets(out)
	out = redactIBANs(out)
	out = redactPhones(out)
	for _, rule := range redactionRules {
		out = rule.re.ReplaceAllString(out, rule.with)
	}
	out = redactAuthSchemes(out)
	out = redactCardNumbers(out)
	return redactSpaceSeparatedSecrets(out)
}

// --- command detection -------------------------------------------------------
//
// Free text that is (or embeds) a raw shell/Windows/PowerShell command is
// replaced wholesale. Legitimate prose that merely mentions a tool must
// survive: "¿Debo usar git o env para esto?", "copy the file", "head of the
// team". The detector is tiered:
//   - strong commands (rm, curl, del, robocopy, Invoke-Expression, ...)
//     count anywhere unless the next word is a conjunction/preposition
//     ("docker o podman", "curl para descargar");
//   - ambiguous words (copy, type, format, net, git, env, go, ...) count
//     only at a command position (start, after ; | & newline, backtick,
//     "comando:") with a plausible argument, or anywhere with a flag, path,
//     file or known subcommand argument ("git status", "net user alice /add");
//   - chained unknown commands count when the chain shape is command-like
//     ("evilcmd --force; othercmd --run", "evilcmd arg1 & othercmd arg2").

var strongCommands = map[string]bool{
	"rm": true, "curl": true, "wget": true, "bash": true, "sh": true,
	"zsh": true, "fish": true, "pwsh": true, "powershell": true, "cmd": true,
	"perl": true, "ruby": true, "php": true, "lua": true, "node": true,
	"deno": true, "bun": true, "npx": true, "npm": true, "pnpm": true,
	"yarn": true, "docker": true, "podman": true, "kubectl": true,
	"helm": true, "chmod": true, "chown": true, "chroot": true, "cat": true,
	"tac": true, "grep": true, "rg": true, "sed": true, "awk": true,
	"find": true, "xargs": true, "ls": true, "cp": true, "mv": true,
	"mkdir": true, "rmdir": true, "ln": true, "dd": true, "mkfs": true,
	"nc": true, "ncat": true, "netcat": true, "socat": true, "ssh": true,
	"scp": true, "sftp": true, "ftp": true, "telnet": true, "rsync": true,
	"eval": true, "exec": true, "systemctl": true, "apt": true,
	"apt-get": true, "dpkg": true, "brew": true, "pip": true, "pipx": true,
	"uv": true, "cargo": true, "rustc": true, "cmake": true, "gcc": true,
	"g++": true, "cc": true, "clang": true, "java": true, "javac": true,
	"mvn": true, "gradle": true, "dotnet": true, "terraform": true,
	"aws": true, "gcloud": true, "az": true, "openssl": true,
	"base64": true, "xxd": true, "sqlite3": true, "mysql": true,
	"psql": true, "mongosh": true, "redis-cli": true, "tar": true,
	"zip": true, "unzip": true, "tee": true, "journalctl": true,
	"printenv": true, "uname": true, "nix": true, "nix-shell": true,
	"wmic": true, "schtasks": true, "reg": true,
	"erase": true, "xcopy": true, "robocopy": true, "shutdown": true,
	"invoke-expression": true, "iex": true, "invoke-webrequest": true,
	"iwr": true, "invoke-restmethod": true, "irm": true,
	"get-content": true, "set-content": true, "remove-item": true,
	"copy-item": true, "move-item": true, "start-process": true,
	"stop-process": true, "restart-computer": true, "stop-computer": true,
	"new-object": true, "set-executionpolicy": true, "certutil": true,
	"bitsadmin": true, "rundll32": true, "regsvr32": true, "mshta": true,
	"wscript": true, "cscript": true, "diskpart": true, "bcdedit": true,
	"fsutil": true, "icacls": true, "takeown": true, "attrib": true,
	"cipher": true, "mklink": true, "subst": true, "netsh": true,
	"taskkill": true, "msiexec": true, "forfiles": true, "pcalua": true,
	"shred": true, "truncate": true, "ssh-keygen": true, "ssh-add": true,
	"gpg": true, "crontab": true, "useradd": true, "usermod": true,
	"userdel": true, "passwd": true, "chpasswd": true, "iptables": true,
	"nft": true, "ufw": true, "nmap": true, "rclone": true,
	"ansible": true, "vault": true, "consul": true, "nomad": true,
	"minikube": true, "docker-compose": true, "podman-compose": true,
	"head": true, "tail": true, "strings": true, "hexdump": true,
	"sudo": true, "doas": true, "runas": true, "python": true,
	"python3": true, "killall": true, "pkill": true, "nohup": true,
	"setsid": true, "regedit": true, "chkdsk": true, "sfc": true,
	"dism": true, "ipconfig": true, "systeminfo": true, "tasklist": true,
	"netstat": true, "nslookup": true, "tracert": true, "traceroute": true,
	"dig": true, "ansible-playbook": true, "vagrant": true, "packer": true,
	"buildah": true, "skopeo": true, "trivy": true, "make": true,
	// Windows admin / credential-access tools and Unix admin tools. These
	// names are not prose words, so they count anywhere with an argument.
	"vssadmin": true, "wbadmin": true, "ntdsutil": true, "psexec": true,
	"psexec64": true, "paexec": true, "osascript": true, "findstr": true,
	"setx": true, "sops": true, "reboot": true, "poweroff": true,
	"halt": true, "dmesg": true, "lsblk": true, "getent": true,
	"mimikatz": true, "procdump": true, "procdump64": true, "dsquery": true,
	"nltest": true, "klist": true, "kinit": true, "vaultcmd": true,
	"diskshadow": true, "esentutl": true, "cmdkey": true, "dsadd": true,
	"dsmod": true, "dsrm": true, "ldifde": true, "csvde": true,
	"ldapsearch": true, "ldapmodify": true, "wevtutil": true,
	"auditpol": true, "secedit": true, "gpupdate": true, "gpresult": true,
	"dcdiag": true, "repadmin": true, "netdom": true, "ktpass": true,
	"setspn": true, "reagentc": true, "manage-bde": true, "qwinsta": true,
	"tscon": true, "secretsdump": true, "lsassy": true, "nanodump": true,
	"gsecdump": true, "pwdump": true, "fgdump": true, "winexe": true,
	"smbexec": true, "wmiexec": true, "atexec": true, "dcomexec": true,
	"rubeus": true, "certipy": true, "sharphound": true, "handlekatz": true,
	"modprobe": true, "insmod": true, "rmmod": true, "sysctl": true,
	"lsmod": true, "lsof": true, "lsusb": true, "lspci": true,
	"lscpu": true, "dmidecode": true, "smartctl": true, "cryptsetup": true,
	"losetup": true, "swapon": true, "swapoff": true, "fdisk": true,
	"wipefs": true, "blkdiscard": true, "mdadm": true, "pvcreate": true,
	"vgcreate": true, "lvcreate": true, "loginctl": true,
	"hostnamectl": true, "timedatectl": true, "udevadm": true,
	"ifconfig": true, "iwconfig": true,
}

// Bare dangerous/admin tools: unlike git/env/docker, these are not choice
// labels, so the bare name alone is already a command ("poweroff",
// "mimikatz", "lsblk"). RedactJevAction still preserves simple tool names.
var bareDangerousCommands = map[string]bool{
	"vssadmin": true, "wbadmin": true, "ntdsutil": true, "psexec": true,
	"psexec64": true, "paexec": true, "osascript": true, "findstr": true,
	"setx": true, "sops": true, "poweroff": true, "dmesg": true,
	"lsblk": true, "getent": true, "mimikatz": true, "procdump": true,
	"procdump64": true, "dsquery": true, "nltest": true, "klist": true,
	"kinit": true, "vaultcmd": true, "diskshadow": true, "esentutl": true,
	"cmdkey": true, "secretsdump": true, "lsassy": true, "nanodump": true,
	"gsecdump": true, "pwdump": true, "fgdump": true, "winexe": true,
	"smbexec": true, "wmiexec": true, "atexec": true, "dcomexec": true,
	"rubeus": true, "certipy": true, "sharphound": true, "handlekatz": true,
	"lsmod": true, "lsof": true, "lsusb": true, "lspci": true,
	"lscpu": true, "dmidecode": true, "cryptsetup": true, "fdisk": true,
	"wipefs": true, "ifconfig": true, "ldapsearch": true, "wevtutil": true,
	"auditpol": true, "secedit": true, "dcdiag": true, "repadmin": true,
	"netdom": true, "ktpass": true, "setspn": true, "reagentc": true,
	"manage-bde": true, "qwinsta": true, "dsadd": true, "dsmod": true,
	"dsrm": true, "ldifde": true, "csvde": true,
	// Windows inventory tools: not prose words, bare name is the command.
	"systeminfo": true, "ipconfig": true, "tasklist": true,
	"netstat": true, "driverquery": true,
}

// Per-command prose arguments: "head count planning", "format options for
// the report", "net revenue growth", "reboot policy". The same word after a
// different command still counts as an argument.
var commandProseArgs = map[string]map[string]bool{
	"head":   {"count": true, "office": true, "teacher": true, "chef": true, "coach": true, "nurse": true, "start": true, "room": true, "quarters": true, "hunter": true, "hunters": true},
	"format": {"options": true, "option": true, "string": true, "specifier": true, "menu": true, "painter": true, "settings": true, "check": true, "checks": true, "validation": true, "requirements": true, "guide": true, "guidelines": true, "rules": true, "rule": true, "type": true, "types": true, "name": true, "names": true},
	"net":    {"revenue": true, "income": true, "profit": true, "profits": true, "margin": true, "worth": true, "zero": true, "effect": true, "effects": true, "result": true, "results": true, "change": true, "changes": true, "sales": true, "earnings": true, "assets": true, "debt": true, "cash": true, "position": true, "migration": true, "exports": true, "imports": true, "loss": true, "losses": true, "growth": true, "present": true, "neutrality": true, "emissions": true, "benefit": true, "benefits": true, "cost": true, "costs": true, "price": true, "value": true, "amount": true, "total": true, "rate": true, "rates": true, "interest": true, "capital": true, "equity": true, "return": true, "returns": true, "yield": true, "inflow": true, "outflow": true, "flow": true, "flows": true, "balance": true, "gain": true, "gains": true, "exposure": true, "risk": true, "demand": true, "supply": true, "production": true, "consumption": true, "spending": true, "savings": true, "investment": true, "investments": true},
	"reboot": {"scheduled": true, "pending": true, "planned": true, "policy": true, "policies": true, "schedule": true, "window": true, "required": true, "procedure": true, "procedures": true, "process": true, "loop": true, "loops": true, "reason": true, "reasons": true, "time": true, "times": true, "count": true, "history": true, "log": true, "logs": true, "notification": true, "warning": true, "message": true, "screen": true, "button": true, "option": true, "options": true, "setting": true, "settings": true, "permission": true, "permissions": true, "access": true, "protection": true, "prevention": true, "detection": true, "recovery": true, "test": true, "tests": true, "testing": true, "plan": true, "plans": true, "checklist": true, "guide": true, "instructions": true, "instruction": true, "command": true, "commands": true, "script": true, "scripts": true, "service": true, "services": true},
	"halt":   {"policy": true, "schedule": true, "window": true, "procedure": true, "process": true, "reason": true, "time": true, "count": true, "history": true, "log": true, "notification": true, "warning": true, "message": true, "screen": true, "button": true, "option": true, "options": true, "settings": true, "permission": true, "protection": true, "prevention": true, "detection": true, "recovery": true, "test": true, "plan": true, "checklist": true, "guide": true, "instructions": true, "command": true, "script": true, "service": true, "trading": true},
	// "ssh key authentication guide", "ssh config file", "ssh tunnel
	// setup" are topics; "ssh -i key host", "ssh user@host" and
	// "ssh host.example.com" (flag/path-like argument) remain commands.
	"ssh": {"key": true, "keys": true, "authentication": true, "auth": true, "config": true, "configuration": true, "guide": true, "tutorial": true, "setup": true, "security": true, "protocol": true, "connection": true, "connections": true, "tunnel": true, "tunneling": true, "tunnelling": true, "forwarding": true, "access": true, "login": true, "server": true, "servers": true, "client": true, "clients": true, "host": true, "hosts": true, "session": true, "sessions": true, "certificate": true, "certificates": true, "fingerprint": true, "hardening": true, "agent": true, "daemon": true, "service": true, "port": true, "ports": true, "user": true, "users": true, "known": true, "trust": true, "encryption": true, "handshake": true},
}

var ambiguousCommands = map[string]bool{
	// "del" is the Windows delete command but also the Spanish contraction
	// de+el ("debajo del umbral", "objetivo del paso"): it only counts at a
	// command position or with a flag/path/file argument ("del /q x.txt").
	"del": true,
	"git": true, "env": true, "go": true, "copy": true, "type": true,
	"format": true, "net": true, "move": true, "ren": true, "rename": true,
	"rd": true, "md": true, "dir": true, "cls": true, "sc": true,
	"ping": true, "host": true, "file": true, "watch": true,
	"install": true, "open": true, "start": true, "stop": true,
	"read": true, "write": true, "test": true, "check": true, "run": true,
	"build": true, "deploy": true, "echo": true, "printf": true,
	"export": true, "source": true, "pwd": true, "whoami": true,
	"touch": true, "kill": true, "mount": true, "umount": true,
	"service": true, "less": true, "more": true, "stat": true, "du": true,
	"df": true, "ps": true, "top": true, "timeout": true, "at": true,
	"ip": true, "ss": true, "arp": true, "route": true, "hostname": true,
	"expand": true, "compact": true, "logoff": true, "quser": true,
	"driverquery": true,
}

// Verbs that are common prose ("start over", "open source", "run tests"):
// they only count as commands with a flag/path/file argument.
var flagOnlyCommands = map[string]bool{
	"start": true, "stop": true, "open": true, "read": true, "write": true,
	"test": true, "check": true, "run": true, "build": true, "deploy": true,
	"get": true, "set": true, "new": true, "remove": true, "clear": true,
	"enable": true, "disable": true, "install": true, "od": true,
	// Common nouns that are also commands with a flag/path argument:
	// "age -d key.age", "history -c", "id -u", "parted /dev/sda" count;
	// "age group", "history lesson", "id verification", "parted ways" do not.
	"age": true, "history": true, "id": true, "parted": true,
}

var knownSubcommands = map[string]map[string]bool{
	"git": {"status": true, "add": true, "commit": true, "push": true, "pull": true, "clone": true, "checkout": true, "reset": true, "clean": true, "rm": true, "config": true, "remote": true, "branch": true, "log": true, "diff": true, "show": true, "init": true, "fetch": true, "merge": true, "rebase": true, "stash": true, "tag": true, "apply": true, "cherry-pick": true, "revert": true, "restore": true, "switch": true, "worktree": true, "submodule": true, "ls-files": true, "cat-file": true, "hash-object": true, "update-index": true, "filter-branch": true, "rev-parse": true, "describe": true, "blame": true, "bisect": true, "grep": true, "mv": true, "archive": true, "bundle": true, "gc": true, "prune": true, "reflog": true, "shortlog": true},
	"go":  {"run": true, "build": true, "test": true, "get": true, "install": true, "mod": true, "env": true, "version": true, "fmt": true, "vet": true, "generate": true, "tool": true, "clean": true, "doc": true, "list": true, "work": true, "fix": true, "bug": true},
	"net": {"user": true, "localgroup": true, "group": true, "share": true, "use": true, "start": true, "stop": true, "view": true, "accounts": true, "session": true, "config": true, "computer": true, "continue": true, "pause": true, "statistics": true, "time": true, "file": true, "print": true, "send": true, "name": true, "help": true, "helpmsg": true},
}

// Words after "net user"/"net share" that make it a metrics phrase, not a
// command: "net user growth", "net share of revenue".
var netProseWords = map[string]bool{
	"growth": true, "retention": true, "churn": true, "engagement": true,
	"activity": true, "metrics": true, "count": true, "number": true,
	"rate": true, "base": true, "acquisition": true, "adds": true,
	"additions": true, "increased": true, "decreased": true, "grew": true,
	"of": true, "de": true, "in": true, "en": true, "for": true, "para": true,
	"is": true, "are": true, "was": true, "que": true, "es": true,
}

// Conjunctions/prepositions: a command name followed by one of these is a
// prose mention ("git o env", "docker para esto", "head of the team").
var proseConnectors = map[string]bool{
	"o": true, "or": true, "y": true, "and": true, "e": true, "vs": true,
	"versus": true, "para": true, "por": true, "en": true, "de": true,
	"del": true, "con": true, "sin": true, "for": true, "with": true,
	"without": true, "of": true, "to": true, "que": true, "es": true,
	"se": true, "al": true, "como": true, "pero": true, "but": true,
	"is": true, "are": true, "was": true, "be": true, "in": true,
	"on": true, "at": true, "by": true, "from": true, "into": true,
	"over": true, "under": true, "not": true, "no": true, "si": true,
	"sí": true, "if": true, "when": true, "cuando": true, "donde": true,
	"where": true, "how": true, "cómo": true, "qué": true, "cuál": true, "cual": true, "which": true, "what": true,
	"más": true, "mas": true, "muy": true, "very": true, "ya": true,
	"también": true, "tambien": true, "also": true, "then": true,
	"luego": true, "después": true, "despues": true, "after": true,
	"before": true, "antes": true, "sure": true, "seguro": true,
	"checking": true, "safety": true, "quality": true, "growth": true,
	"editing": true, "writing": true, "reading": true, "forward": true,
	"backward": true, "onward": true, "chamber": true, "switch": true,
	"source": true, "loss": true, "only": true,
}

// Articles: "copy the file" / "format the document" are prose, but a strong
// command at a command position with an article argument is still a command
// ("xcopy a b").
var proseArticles = map[string]bool{
	"the": true, "a": true, "an": true, "la": true, "el": true,
	"los": true, "las": true, "un": true, "una": true, "unos": true,
	"unas": true, "this": true, "that": true, "esto": true, "eso": true,
	"esta": true, "este": true, "mi": true, "tu": true, "su": true,
	"my": true, "your": true, "our": true, "their": true, "his": true,
	"her": true, "its": true, "all": true, "todo": true, "toda": true,
	"todos": true, "todas": true, "each": true, "cada": true,
}

var (
	commandWordRe = regexp.MustCompile(`(?i)(?:^|[\s;|&` + "`" + `$(:=\[{<"'])([A-Za-z][A-Za-z0-9+._-]*)(?:\.exe|\.bat|\.cmd|\.ps1|\.sh)?\b`)
	// PowerShell cmdlets are case-insensitive: get-childitem, invoke-command,
	// new-localuser and clear-history count exactly like their capitalized
	// forms. Known prose compounds are excluded in hasCmdlet below.
	// Boundaries matter: a cmdlet is a standalone token, not a segment of a
	// hyphenated id ("perm-new-after-clear" is an id, not New-After).
	cmdletRe     = regexp.MustCompile(`(?i)(?:^|[\s;|&` + "`" + `$(:=\[{<"'])((?:Invoke|Get|Set|Remove|Copy|Move|Start|Stop|Restart|New|Test|Out|Select|Where|ForEach|Write|Read|Add|Clear|Enable|Disable|Install|Uninstall|Export|Import|ConvertTo|ConvertFrom|Enter|Exit|Push|Pop|Join|Split|Measure|Sort|Group|Format|Update|Register|Unregister|Use|Show|Hide|Save|Restore|Connect|Disconnect|Send|Receive|Resolve|Grant|Revoke|Protect|Unprotect|Lock|Unlock|Mount|Dismount|Suspend|Resume|Wait|Approve|Deny|Block|Unblock|Request|Publish|Sync|Backup|Checkpoint|Convert|Debug|Trace|Search|Find|Limit|Optimize|Repair|Reset|Resize|Initialize)-[A-Za-z]{3,})(?:$|[\s;|&)\]},'"=` + "`" + `]|:[\\/])`)
	chainOpRe    = regexp.MustCompile(`&&|\|\||\$\(`)
	redirectRe   = regexp.MustCompile(`(?:^|\s)(?:\d?>>?|<)\s*(\S+)`)
	assignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=[^\s]+\s+(\S+)\s+(\S+)`)
)

func firstToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], `"'.,;:!?()[]{}`)
}

func tokenAfter(s string, end int) (string, string) {
	rest := strings.TrimSpace(s[end:])
	if rest == "" {
		return "", ""
	}
	fields := strings.Fields(rest)
	tok := strings.Trim(fields[0], `"'.,;:!?()[]{}`)
	next := ""
	if len(fields) > 1 {
		next = strings.Trim(fields[1], `"'.,;:!?()[]{}`)
	}
	return tok, next
}

func looksLikeFlagOrPath(tok string) bool {
	if tok == "" {
		return false
	}
	if tok == "REDACTADO" {
		return true // a secret/path already redacted in the first pass
	}
	if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "/") && len(tok) <= 4 {
		return true // -rf, --force, /q, /s, /FS:NTFS
	}
	if strings.ContainsAny(tok, `/\~$*=@`) {
		return true
	}
	if len(tok) >= 2 && tok[1] == ':' {
		return true // C: drive
	}
	// File name with an extension: secret.txt, app.log, script.ps1.
	if i := strings.LastIndex(tok, "."); i > 0 && i < len(tok)-1 {
		ext := tok[i+1:]
		if len(ext) <= 8 {
			return true
		}
	}
	return false
}

func atCommandPosition(s string, start int) bool {
	prefix := strings.TrimSpace(s[:start])
	if prefix == "" {
		return true
	}
	last := prefix[len(prefix)-1]
	switch last {
	case ';', '|', '&', '\n', '`', '(', ':', '=', '{', '[', '<', '"', '\'':
		return true
	}
	// "comando: del ...", "ejecuta del ...", "run del ..." handled by the
	// strong-command tier; a leading quote/backtick counts as position.
	return false
}

// Hyphenated prose compounds that match the cmdlet shape but are not
// PowerShell: "get-started guide", "read-only access", "use-case analysis".
var proseCmdletCompounds = map[string]bool{
	"get-started": true, "get-ready": true, "get-together": true,
	"get-away": true, "set-up": true, "set-aside": true, "set-back": true,
	"set-off": true, "set-piece": true, "set-point": true, "set-list": true,
	"set-ready": true, "read-only": true, "read-write": true,
	"write-only": true, "write-ahead": true, "write-protected": true,
	"write-up": true, "clear-cut": true, "clear-eyed": true,
	"clear-out": true, "new-hire": true, "new-born": true, "new-age": true,
	"new-comer": true, "start-up": true, "start-over": true,
	"start-date": true, "start-time": true, "copy-paste": true,
	"copy-cat": true, "move-out": true, "test-driven": true,
	"test-case": true, "test-suite": true, "test-plan": true,
	"export-ready": true, "import-ready": true, "use-case": true,
	"search-engine": true, "reset-button": true, "show-case": true,
	"connect-the": true, "lock-out": true, "find-out": true,
	"save-as": true, "send-off": true, "lock-in": true, "move-in": true,
	"move-on": true, "get-out": true, "set-out": true, "read-out": true,
	"write-out": true, "clear-out-of": true,
}

func hasCmdlet(s string) bool {
	for _, m := range cmdletRe.FindAllStringSubmatch(s, -1) {
		if !proseCmdletCompounds[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// isProseComparison reports a plain-words comparison phrase with no flags,
// paths, files, chains or dangerous tools: "docker compose vs kubernetes",
// "git vs env", "kubernetes versus docker compose". Secrets have already
// been redacted, so a [REDACTADO] token disqualifies the exemption.
func isProseComparison(s string) bool {
	lower := strings.ToLower(s)
	if !strings.Contains(lower, " vs ") && !strings.Contains(lower, " vs. ") &&
		!strings.Contains(lower, " versus ") {
		return false
	}
	for _, field := range strings.Fields(s) {
		tok := strings.ToLower(strings.Trim(field, `"'.,;:!?()[]{}`+"`¿?¡!"))
		if tok == "" {
			continue
		}
		if bareDangerousCommands[tok] {
			return false
		}
		switch tok {
		case "rm", "del", "erase", "format", "shutdown", "reboot", "poweroff", "halt":
			return false
		}
		if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "/") ||
			strings.ContainsAny(tok, `/\=. $`+"`"+`;|&<>()[]{}:`) {
			return false
		}
	}
	return true
}

var redactedCommandTailRe = regexp.MustCompile(`(?i)\[REDACTADO\]\s+(?:--?[A-Za-z]|/[A-Za-z]\b|delete\b|sekurlsa|lsadump|logonpasswords|privilege::|token::)`)

func looksLikeCommand(s string) bool {
	if isProseComparison(s) {
		return false
	}
	// A bare dangerous/admin tool name alone is already a command.
	if fields := strings.Fields(strings.Trim(s, " \t\r\n`\"'¿?¡!()[]{}.,;:")); len(fields) == 1 {
		word := strings.ToLower(strings.Trim(fields[0], `"'.,;:!?()[]{}`+"`"))
		word = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(word, ".exe"), ".bat"), ".cmd")
		if bareDangerousCommands[word] {
			return true
		}
	}
	// A redacted path followed by flags/subcommands was a command invoked
	// by path: "[REDACTADO] delete shadows", "[REDACTADO] --force".
	if redactedCommandTailRe.MatchString(s) {
		return true
	}
	if chainOpRe.MatchString(s) {
		// "¿Uso && o || en bash?" is prose about operators; a chain with an
		// actual invocation on either side is a command.
		if !proseOperatorMention(s) {
			return true
		}
	}
	if hasCmdlet(s) {
		return true
	}
	if m := redirectRe.FindStringSubmatchIndex(s); m != nil {
		before := strings.TrimSpace(s[:m[0]])
		target := strings.Trim(s[m[2]:m[3]], `"'.,;:!?()[]{}`)
		if before != "" && (looksLikeFlagOrPath(target) || commandSegmentLike(before) || strings.Contains(s, ">>") || strings.Contains(s, "2>")) {
			return true
		}
	}
	for _, loc := range commandWordRe.FindAllStringSubmatchIndex(s, -1) {
		word := strings.ToLower(s[loc[2]:loc[3]])
		if !strongCommands[word] && !ambiguousCommands[word] && !flagOnlyCommands[word] {
			if base, _, ok := strings.Cut(word, "."); ok {
				word = base // mkfs.ext4, python3.11, del.exe
			}
		}
		strong := strongCommands[word]
		ambiguous := ambiguousCommands[word]
		flagOnly := flagOnlyCommands[word]
		if !strong && !ambiguous && !flagOnly {
			continue
		}
		if loc[1] < len(s) && s[loc[1]] == '=' {
			continue // assignment / query parameter name, not an invocation
		}
		arg, next := tokenAfter(s, loc[1])
		if arg == "" {
			// A bare dangerous/admin tool at the end is still an
			// invocation ("ejecuta systeminfo", "... [REDACTADO]
			// mimikatz"), unless a connector/article makes it a prose
			// mention ("output of systeminfo", "systeminfo vs ipconfig")
			// or it is a plain choice label (git, env, shutdown).
			if bareDangerousCommands[word] {
				prev := ""
				if fields := strings.Fields(s[:loc[2]]); len(fields) > 0 {
					prev = strings.ToLower(strings.Trim(fields[len(fields)-1], `"'.,;:!?()[]{}`+"`"))
				}
				if prev != "" && !proseConnectors[prev] && !proseArticles[prev] {
					return true
				}
			}
			continue
		}
		lowerArg := strings.ToLower(arg)
		position := atCommandPosition(s, loc[2])
		// Known subcommands: git status, go run, net user alice /add.
		if subs, ok := knownSubcommands[word]; ok && subs[lowerArg] {
			if word == "net" && netProseWords[strings.ToLower(next)] {
				continue
			}
			if word == "net" && next == "" && !position {
				continue // "the net user count" style mention without position
			}
			return true
		}
		if word == "env" {
			// env FOO=bar cmd, env -i, env python script.py.
			if strings.Contains(arg, "=") || strings.HasPrefix(arg, "-") || strongCommands[lowerArg] || ambiguousCommands[lowerArg] && knownSubcommands[lowerArg] != nil {
				return true
			}
			continue
		}
		if word == "git" || word == "go" {
			if strings.HasPrefix(arg, "-") {
				return true // git --version, go -h style invocation
			}
			continue // git o env / go live: prose mention
		}
		// "docker compose" as a topic/label, not an invocation:
		// "docker compose vs kubernetes", "docker compose for local dev".
		// "docker compose up/-f/exec ..." remains a command.
		if (word == "docker" || word == "podman") && lowerArg == "compose" {
			switch strings.ToLower(next) {
			case "", "vs", "versus", "or", "o", "for", "para", "with", "con", "in", "en", "on":
				continue
			}
		}
		// Per-command prose arguments: "head count planning",
		// "format options for the report", "net revenue growth".
		proseArgs := commandProseArgs[word]
		if word == "poweroff" || word == "shutdown" {
			proseArgs = commandProseArgs["reboot"]
		}
		if proseArgs[lowerArg] {
			continue
		}
		if proseConnectors[lowerArg] {
			continue
		}
		if proseArticles[lowerArg] {
			if strong && position {
				return true // xcopy a b
			}
			continue // copy the file, format the document
		}
		if looksLikeFlagOrPath(arg) {
			return true
		}
		if flagOnly {
			continue
		}
		if strong {
			return true
		}
		if ambiguous && position {
			return true
		}
	}
	return chainedUnknownCommand(s)
}

func proseOperatorMention(s string) bool {
	// Mentions of && / || as operators: "¿Uso && o || en bash?",
	// "operador && y ||". If a segment is a bare operator phrase with prose
	// connectors and no invocation, keep it.
	lower := strings.ToLower(s)
	if strings.Contains(lower, "operador") || strings.Contains(lower, "operator") {
		return true
	}
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '&' || r == '|' }) {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		fields := strings.Fields(seg)
		if len(fields) >= 2 && !proseConnectors[strings.ToLower(strings.Trim(fields[1], `"'.,;:!?`))] && !proseArticles[strings.ToLower(strings.Trim(fields[1], `"'.,;:!?`))] {
			return false
		}
	}
	return true
}

// commandSegmentLike reports whether a chain segment looks like an invocation:
// token + argument, with no prose connectors/articles, and some command-ish
// signal (flag, path, file, digit/underscore/hyphen token, or 3+ tokens).
func commandSegmentLike(seg string) bool {
	seg = strings.Trim(seg, " \t\r\n`\"'¿?¡!()[]{}")
	fields := strings.Fields(seg)
	if len(fields) < 2 {
		return false
	}
	for _, f := range fields {
		lf := strings.ToLower(strings.Trim(f, `"'.,;:!?()[]{}`))
		if proseConnectors[lf] || proseArticles[lf] {
			return false
		}
	}
	if len(fields) >= 3 {
		return true
	}
	plain := true
	for _, f := range fields {
		for _, r := range strings.Trim(f, `"'.,;:!?()[]{}`) {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				plain = false
			}
		}
	}
	if plain {
		return true
	}
	for _, f := range fields {
		if looksLikeFlagOrPath(strings.Trim(f, `"'.,;:!?()[]{}`)) {
			return true
		}
		if strings.ContainsAny(f, "0123456789_-") {
			return true
		}
	}
	return false
}

func chainedUnknownCommand(s string) bool {
	// Backtick-quoted invocation: `evilcmd --force`.
	if i := strings.Index(s, "`"); i >= 0 {
		if j := strings.Index(s[i+1:], "`"); j > 0 {
			if commandSegmentLike(s[i+1 : i+1+j]) {
				return true
			}
		}
	}
	// Assignment-prefixed invocation: FOO=bar evilcmd arg.
	if m := assignmentRe.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		if !proseConnectors[strings.ToLower(m[2])] && !proseArticles[strings.ToLower(m[2])] {
			return true
		}
	}
	for _, sep := range []string{";", "|", " & ", "\n"} {
		if !strings.Contains(s, sep) {
			continue
		}
		parts := strings.Split(s, sep)
		like := 0
		for _, part := range parts {
			if commandSegmentLike(part) {
				like++
			}
		}
		if sep == "|" && like >= 1 && len(parts) >= 2 {
			// A pipe feeding from/into an invocation; single-token option
			// separators ("git | env") never reach here.
			return true
		}
		if like >= 2 {
			return true
		}
	}
	return false
}

// RedactJevText removes secrets, sensitive paths/emails and free text that
// looks like a raw or chained shell command. Used both when storing layers and
// when exporting/reporting them.
func RedactJevText(s string) string {
	out := strings.TrimSpace(RedactJevSecrets(s))
	if out == "" {
		return ""
	}
	if looksLikeCommand(out) {
		return "[REDACTADO]"
	}
	return out
}

// RedactJevAction redacts secrets and command lines while preserving simple
// tool names such as bash/edit/shell.
func RedactJevAction(s string) string {
	out := strings.TrimSpace(RedactJevSecrets(s))
	if strings.ContainsAny(out, " \t\r\n|;&`$()") && looksLikeCommand(out) {
		return "[REDACTADO]"
	}
	return out
}

func uniqueRedactedKey(base string, used map[string]bool) string {
	if base == "" {
		base = "[REDACTADO]"
	}
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s#%d", base, i)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

func sortedKeys[V any](in map[string]V) []string {
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func RedactJevOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = RedactJevText(in[k])
	}
	return out
}

func RedactJevProbabilities(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = in[k]
	}
	return out
}

func redactJevNestedOptions(in map[string]map[string]string) map[string]map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	used := make(map[string]bool, len(in))
	for _, k := range sortedKeys(in) {
		key := uniqueRedactedKey(RedactJevText(k), used)
		out[key] = RedactJevOptions(in[k])
	}
	return out
}

func sanitizeLearningDecision(row LearningDecision) LearningDecision {
	row.DecisionID = RedactJevText(row.DecisionID)
	row.Type = RedactJevText(row.Type)
	row.ProjectID = RedactJevText(row.ProjectID)
	row.RunID = RedactJevText(row.RunID)
	row.StepID = RedactJevText(row.StepID)
	row.PlanID = RedactJevText(row.PlanID)
	row.Mode = RedactJevText(row.Mode)
	row.Question = RedactJevText(row.Question)
	row.Options = RedactJevOptions(row.Options)
	row.Choice = RedactJevText(row.Choice)
	row.Risk = RedactJevText(row.Risk)
	row.Action = RedactJevAction(row.Action)
	row.FallbackReason = RedactJevText(row.FallbackReason)
	row.SkippedReason = RedactJevText(row.SkippedReason)
	row.Outcome = RedactJevText(row.Outcome)
	row.OutcomeSource = RedactJevText(row.OutcomeSource)
	row.OutcomeNote = RedactJevText(row.OutcomeNote)
	row.HumanDecision = RedactJevText(row.HumanDecision)
	row.RetryOutcome = RedactJevText(row.RetryOutcome)
	return row
}

func sanitizeJevDecision(d JevDecision) JevDecision {
	d.ID = RedactJevText(d.ID)
	d.Mode = RedactJevText(d.Mode)
	d.Question = RedactJevText(d.Question)
	d.Options = RedactJevOptions(d.Options)
	d.Choice = RedactJevText(d.Choice)
	d.Probabilities = RedactJevProbabilities(d.Probabilities)
	d.SkippedReason = RedactJevText(d.SkippedReason)
	d.FallbackReason = RedactJevText(d.FallbackReason)
	d.Model = RedactJevText(d.Model)
	d.ModelUsed = RedactJevText(d.ModelUsed)
	d.WouldAction = RedactJevText(d.WouldAction)
	d.FailureClass = RedactJevText(d.FailureClass)
	d.FailureOutcome = RedactJevText(d.FailureOutcome)
	d.FailureOutcomeSource = RedactJevText(d.FailureOutcomeSource)
	d.Outcome = RedactJevText(d.Outcome)
	d.OutcomeSource = RedactJevText(d.OutcomeSource)
	d.OutcomeNote = RedactJevText(d.OutcomeNote)
	d.HumanDecision = RedactJevText(d.HumanDecision)
	d.RetryOutcome = RedactJevText(d.RetryOutcome)
	return d
}

func sanitizeJevRouting(r JevRouting) JevRouting {
	r.ID = RedactJevText(r.ID)
	r.Mode = RedactJevText(r.Mode)
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.Probabilities = RedactJevProbabilities(r.Probabilities)
	r.PreviousModel = RedactJevText(r.PreviousModel)
	r.RoutedModel = RedactJevText(r.RoutedModel)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevText(r.Model)
	r.ModelUsed = RedactJevText(r.ModelUsed)
	r.Outcome = RedactJevText(r.Outcome)
	r.OutcomeSource = RedactJevText(r.OutcomeSource)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizePermissionDecision(p JevPermissionDecision) JevPermissionDecision {
	p.ID = RedactJevText(p.ID)
	p.RequestID = RedactJevText(p.RequestID)
	p.SessionID = RedactJevText(p.SessionID)
	p.Mode = RedactJevText(p.Mode)
	p.Question = RedactJevText(p.Question)
	p.Options = RedactJevOptions(p.Options)
	p.Action = RedactJevAction(p.Action)
	if len(p.Resources) > 0 {
		resources := make([]string, 0, len(p.Resources))
		for _, res := range p.Resources {
			resources = append(resources, RedactJevText(res))
		}
		p.Resources = resources
	}
	p.Risk = RedactJevText(p.Risk)
	p.Probabilities = RedactJevProbabilities(p.Probabilities)
	p.SkippedReason = RedactJevText(p.SkippedReason)
	p.FallbackReason = RedactJevText(p.FallbackReason)
	p.Model = RedactJevText(p.Model)
	p.ModelUsed = RedactJevText(p.ModelUsed)
	p.HumanDecision = RedactJevText(p.HumanDecision)
	p.Outcome = RedactJevText(p.Outcome)
	p.OutcomeSource = RedactJevText(p.OutcomeSource)
	p.OutcomeNote = RedactJevText(p.OutcomeNote)
	return p
}

func sanitizePlanReview(r JevPlanReview) JevPlanReview {
	r.ID = RedactJevText(r.ID)
	r.PlanID = RedactJevText(r.PlanID)
	r.ProjectID = RedactJevText(r.ProjectID)
	r.Mode = RedactJevText(r.Mode)
	r.Question = RedactJevText(r.Question)
	r.Options = RedactJevOptions(r.Options)
	r.Choice = RedactJevText(r.Choice)
	r.Probabilities = RedactJevProbabilities(r.Probabilities)
	r.FallbackReason = RedactJevText(r.FallbackReason)
	r.SkippedReason = RedactJevText(r.SkippedReason)
	r.Model = RedactJevText(r.Model)
	r.ModelUsed = RedactJevText(r.ModelUsed)
	r.Outcome = RedactJevText(r.Outcome)
	r.OutcomeSource = RedactJevText(r.OutcomeSource)
	r.OutcomeNote = RedactJevText(r.OutcomeNote)
	return r
}

func sanitizeRunAnalysis(a JevAnalysis) JevAnalysis {
	a.ID = RedactJevText(a.ID)
	a.Mode = RedactJevText(a.Mode)
	a.Cause = RedactJevText(a.Cause)
	a.PlanAdjustment = RedactJevText(a.PlanAdjustment)
	a.RetryRecommendation = RedactJevText(a.RetryRecommendation)
	a.WeakStep = RedactJevText(a.WeakStep)
	a.WeakStepTitle = RedactJevText(a.WeakStepTitle)
	a.CauseProbabilities = RedactJevProbabilities(a.CauseProbabilities)
	a.PlanAdjustProbabilities = RedactJevProbabilities(a.PlanAdjustProbabilities)
	a.RetryProbabilities = RedactJevProbabilities(a.RetryProbabilities)
	a.WeakStepProbabilities = RedactJevProbabilities(a.WeakStepProbabilities)
	a.Options = redactJevNestedOptions(a.Options)
	a.FallbackReason = RedactJevText(a.FallbackReason)
	a.SkippedReason = RedactJevText(a.SkippedReason)
	a.Model = RedactJevText(a.Model)
	a.ModelUsed = RedactJevText(a.ModelUsed)
	a.Outcome = RedactJevText(a.Outcome)
	a.OutcomeSource = RedactJevText(a.OutcomeSource)
	a.OutcomeNote = RedactJevText(a.OutcomeNote)
	return a
}

func sanitizeAuditRecord(rec JevAuditRecord) JevAuditRecord {
	rec.DecisionID = RedactJevText(rec.DecisionID)
	rec.Type = RedactJevText(rec.Type)
	rec.ProjectID = RedactJevText(rec.ProjectID)
	rec.PlanID = RedactJevText(rec.PlanID)
	rec.RunID = RedactJevText(rec.RunID)
	rec.StepID = RedactJevText(rec.StepID)
	rec.RequestID = RedactJevText(rec.RequestID)
	rec.SessionID = RedactJevText(rec.SessionID)
	rec.Mode = RedactJevText(rec.Mode)
	rec.Question = RedactJevText(rec.Question)
	rec.Choice = RedactJevText(rec.Choice)
	rec.Probabilities = RedactJevProbabilities(rec.Probabilities)
	rec.Options = RedactJevOptions(rec.Options)
	rec.Risk = RedactJevText(rec.Risk)
	rec.SkippedReason = RedactJevText(rec.SkippedReason)
	rec.FallbackReason = RedactJevText(rec.FallbackReason)
	rec.Model = RedactJevText(rec.Model)
	rec.ModelUsed = RedactJevText(rec.ModelUsed)
	rec.FailureClass = RedactJevText(rec.FailureClass)
	rec.AnalysisCause = RedactJevText(rec.AnalysisCause)
	rec.AnalysisRetry = RedactJevText(rec.AnalysisRetry)
	rec.AnalysisWeakStep = RedactJevText(rec.AnalysisWeakStep)
	rec.AnalysisWeakTitle = RedactJevText(rec.AnalysisWeakTitle)
	rec.Outcome = RedactJevText(rec.Outcome)
	rec.OutcomeSource = RedactJevText(rec.OutcomeSource)
	rec.OutcomeNote = RedactJevText(rec.OutcomeNote)
	rec.HumanDecision = RedactJevText(rec.HumanDecision)
	rec.RetryOutcome = RedactJevText(rec.RetryOutcome)
	return rec
}
