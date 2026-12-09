// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestScriptWindows : contrôles du script PowerShell sans PowerShell (la CI
// Windows le lance pour de vrai, voir .github/workflows/ci.yml).
func TestScriptWindows(t *testing.T) {
	s := ScriptWindows
	if !bytes.HasPrefix(s, []byte("\xef\xbb\xbf")) {
		t.Fatal("marque UTF-8 (BOM) absente : PowerShell 5.1 lirait le script en ANSI")
	}
	texte := string(s[3:])
	if !utf8.ValidString(texte) {
		t.Fatal("script pas en UTF-8")
	}
	// Tirets et guillemets typographiques : PowerShell en traite certains
	// comme des tirets ou des guillemets ASCII (source d'erreurs).
	for i, r := range texte {
		if (r >= 0x2010 && r <= 0x201f) || r == 0x2026 {
			t.Fatalf("caractère %U à l'octet %d", r, i)
		}
	}
	for _, interdit := range []string{"Invoke-Expression", "iex ", "DownloadString", "-SkipCertificateCheck", "ServerCertificateValidationCallback"} {
		if strings.Contains(texte, interdit) {
			t.Errorf("%q dans le script", interdit)
		}
	}
	for _, attendu := range []string{
		"$ErrorActionPreference = 'Stop'",
		"Set-StrictMode",
		"IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)",
		"Get-FileHash -Algorithm SHA256",
		"X-Mirador-SHA256",
		"systeme=windows",
		"-service installer",
		"-service desinstaller",
		"-verifier",
		"UTF8Encoding $false",
		"$env:MIRADOR_JETON",
		"^https://",
	} {
		if !strings.Contains(texte, attendu) {
			t.Errorf("%q absent du script", attendu)
		}
	}
	// Le jeton ne part que dans l'en-tête, jamais dans l'adresse.
	for _, l := range strings.Split(texte, "\n") {
		if strings.Contains(l, "$url =") && strings.Contains(l, "Jeton") {
			t.Errorf("jeton dans l'adresse : %s", l)
		}
	}
}
