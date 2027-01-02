// SPDX-License-Identifier: GPL-3.0-or-later

package logs

import (
	"strings"
	"testing"
)

// Secrets qui partaient en clair : schémas d'autorisation moins courants et
// options d'une ligne de commande séparées de leur valeur par une espace.
func TestMasqueAutorisationEtOptions(t *testing.T) {
	m, err := NewMasqueur(ModelesPlancher, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{
		"> Authorization: ApiKey S3CRETabc123==",
		"Authorization: SSWS S3CRETabc123",
		"Authorization: GenieKey S3CRETabc123",
		"Authorization: Splunk S3CRETabc123",
		"Authorization: Inconnu S3CRETabc123 suite",
		"Proxy-Authorization: Inconnu S3CRETabc123",
		"Authorization: Negotiate S3CRETabcdefghijklmnopqrstuv",
		`{"authorization":"ApiKey S3CRETabc123"}`,
		`{\"authorization\":\"Inconnu S3CRETabc123\"}`,
		"Authorization: Bearer S3CRETabc123",
		"COMMAND=/usr/bin/kubeadm join --token S3CRETabc123 10.0.0.1:6443",
		"COMMAND=/usr/bin/x --api-key S3CRETabc123",
		"COMMAND=/usr/bin/x --apikey S3CRETabc123",
		"COMMAND=/usr/bin/x --secret S3CRETabc123",
		"COMMAND=/usr/bin/x --client-secret 'S3CRETabc123'",
		`COMMAND=/usr/bin/x --auth_token "S3CRETabc123"`,
		"aws --secret-access-key S3CRETabc123 s3 ls",
		"mc --access-key S3CRETabc123 ls",
		"--token manquant ? --token S3CRETabc123",
	} {
		if r := m.Masquer(l); strings.Contains(r, "S3CRET") || !strings.Contains(r, masqueTexte) {
			t.Errorf("secret en clair : %s → %s", l, r)
		}
	}
	// Jeton de kubeadm, et reste de la ligne gardé.
	if r := m.Masquer("kubeadm join 10.0.0.1:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:12"); r != "kubeadm join 10.0.0.1:6443 --token *** --discovery-token-ca-cert-hash sha256:12" {
		t.Errorf("kubeadm : %s", r)
	}
	if r, genre := m.MasquerVoir("Authorization: ApiKey S3CRETabc123"); genre != "autorisation" {
		t.Errorf("secret masqué mais pas signalé : %s %q", r, genre)
	}
}

// Les phrases ordinaires gardent leurs mots (le premier mot après
// « Authorization: » était déjà masqué, le reste ne l'est pas).
func TestMasqueLaisseLesPhrases(t *testing.T) {
	m, err := NewMasqueur(ModelesPlancher, nil)
	if err != nil {
		t.Fatal(err)
	}
	for l, attendu := range map[string]string{
		"error: --token is required":                         "",
		"use --token to authenticate, --secret for the rest": "",
		"flag --api-key requires a value":                    "",
		"read --secret /run/secrets/db":                      "",
		"Accepted publickey for bob from 10.0.0.1 port 22":   "",
		"Authorization: required for bob":                    "Authorization: *** for bob",
		"Authorization: failed 192.168.1.20 refused":         "Authorization: *** 192.168.1.20 refused",
		"authorization: denied 2027-01-02T10:00:00Z":         "authorization: *** 2027-01-02T10:00:00Z",
	} {
		if attendu == "" {
			attendu = l
		}
		if r := m.Masquer(l); r != attendu {
			t.Errorf("%q → %q, attendu %q", l, r, attendu)
		}
	}
}
