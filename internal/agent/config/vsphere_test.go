// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
	"time"
)

func TestValiderVSphere(t *testing.T) {
	connus := map[string]bool{"esxi-1": true}
	bon := VSphere{Machine: "esxi-1", Adresse: "https://192.168.1.30", Utilisateur: "lecture@vsphere.local", MotDePasse: "x"}
	if err := validerVSphere([]VSphere{bon}, connus); err != nil {
		t.Fatal(err)
	}
	mod := func(v VSphere, f func(*VSphere)) VSphere { f(&v); return v }
	for nom, v := range map[string]VSphere{
		"inconnu":          mod(bon, func(v *VSphere) { v.Machine = "autre" }),
		"http":             mod(bon, func(v *VSphere) { v.Adresse = "http://192.168.1.30" }),
		"chemin":           mod(bon, func(v *VSphere) { v.Adresse = "https://192.168.1.30/sdk" }),
		"publique":         mod(bon, func(v *VSphere) { v.Adresse = "https://8.8.8.8" }),
		"empreinte":        mod(bon, func(v *VSphere) { v.Empreinte = "abc" }),
		"sans utilisateur": mod(bon, func(v *VSphere) { v.Utilisateur = "" }),
		"contrôle":         mod(bon, func(v *VSphere) { v.MotDePasse = "a\nsecret" }),
		"intervalle":       mod(bon, func(v *VSphere) { v.Intervalle = Duree(20 * time.Second) }),
	} {
		err := validerVSphere([]VSphere{v}, connus)
		if err == nil {
			t.Errorf("%s : accepté", nom)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s : mot de passe recopié dans l'erreur", nom)
		}
	}
	if err := validerVSphere([]VSphere{bon, bon}, connus); err == nil {
		t.Error("deux hôtes pour un équipement acceptés")
	}
	if err := validerVSphere([]VSphere{mod(bon, func(v *VSphere) { v.MotDePasse = PrefixeSecretChiffre + strings.Repeat("A", 60) })}, connus); err != nil {
		t.Error(err)
	}
}
