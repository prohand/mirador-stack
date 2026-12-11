// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// Machines exclues d'une règle (SPEC § 202) et page Règles simplifiée
// (SPEC § 203) : recherche, filtres, groupes repliés, onglet Import / export.
func TestReglesSaufEtListe(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	rs := []alertes.Regle{
		{Nom: "DisqueTest", Groupe: "disques", Expr: `disque > 90`, Gravite: "warning", Active: true},
		{Nom: "ChargeTest", Groupe: "charge", Expr: `node_load5 > 10`, Gravite: "critical", Active: false},
		{Nom: "ModeleTest", Groupe: "charge", Expr: `node_load5 > 20`, Gravite: "warning", Active: true, Origine: "modele:linux"},
	}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, rs, "test", m); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, groupe, cree_le, vu_le) VALUES ('pbs', 'approuvee', 'agent', 'sauvegarde', 1, ?), ('web1', 'approuvee', 'agent', '', 1, ?)`,
		m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)

	// Liste : groupes repliés (aucune alerte), bouton « Exclure… », import
	// déplacé dans son onglet.
	_, corps, _ := b.get(cl, "/rules")
	if strings.Contains(corps, `<details class="carte groupe-regles" open>`) || !strings.Contains(corps, `href="/rules/except/DisqueTest"`) ||
		strings.Contains(corps, `action="/rules/import"`) || !strings.Contains(corps, `href="/rules/import"`) {
		t.Error("liste : groupes ouverts, lien Exclure absent ou import encore sur la page")
	}
	// Filtre « désactivées » : seule ChargeTest, groupe ouvert.
	_, corps, _ = b.get(cl, "/rules?f=desactivees")
	if !strings.Contains(corps, "/rules/edit/ChargeTest") || strings.Contains(corps, "/rules/edit/DisqueTest") || !strings.Contains(corps, " open>") {
		t.Error("filtre désactivées")
	}
	// Recherche dans l'expression.
	_, corps, _ = b.get(cl, "/rules?q=disque")
	if !strings.Contains(corps, "/rules/edit/DisqueTest") || strings.Contains(corps, "/rules/edit/ChargeTest") {
		t.Error("recherche")
	}
	if _, corps, _ = b.get(cl, "/rules?q=introuvable"); !strings.Contains(corps, "Aucune règle ne correspond.") {
		t.Error("recherche sans résultat")
	}
	if code, corps, _ := b.get(cl, "/rules/import"); code != 200 || !strings.Contains(corps, `action="/rules/import"`) || !strings.Contains(corps, `href="/rules/export.yaml"`) {
		t.Errorf("onglet Import / export : %d", code)
	}

	// Page des exclusions (grand parc : pas une case par machine) : parc
	// en suggestions ; lien « ajouter » de la fiche d'une alerte : champ
	// prérempli.
	code, corps, _ := b.get(cl, "/rules/except/DisqueTest?ajouter=web1")
	if code != 200 || !strings.Contains(corps, `<option value="pbs">`) || !strings.Contains(corps, `name="autres" list="parc-sauf" value="web1"`) ||
		strings.Contains(corps, `type="checkbox" name="machine"`) {
		t.Fatalf("page des exclusions : %d", code)
	}
	if code, _, _ := b.get(cl, "/rules/except/Inconnue"); code != http.StatusNotFound {
		t.Errorf("règle inconnue : %d", code)
	}
	// Mode administration fermé, sans code 2FA : refusé (exclure fait
	// taire des alertes).
	b.quitterModeAdmin(cl)
	csrf := b.csrf(cl, "/rules/except/DisqueTest")
	b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"DisqueTest"}, "machine": {"pbs"}})
	if s, _ := alertes.LireSauf(t.Context(), b.c.db); len(s) != 0 {
		t.Fatalf("enregistré sans code : %v", s)
	}
	code, _, h := b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"DisqueTest"}, "machine": {"pbs"},
		"autres": {"192.0.2.7:9100 sonde-x,"}, "code": {b.code(secret)}})
	if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/rules?q=DisqueTest") {
		t.Fatalf("enregistrement : %d %s", code, h.Get("Location"))
	}
	if s, _ := alertes.LireSauf(t.Context(), b.c.db); strings.Join(s["DisqueTest"], ",") != "192.0.2.7:9100,pbs,sonde-x" {
		t.Fatalf("liste : %v", s)
	}
	// Exclues : en cases cochées, retirées des suggestions.
	_, corps, _ = b.get(cl, "/rules/except/DisqueTest")
	if !strings.Contains(corps, `value="pbs" checked>`) || !strings.Contains(corps, `value="sonde-x" checked>`) || strings.Contains(corps, `<option value="pbs">`) {
		t.Error("exclues : cases ou suggestions")
	}
	// Nom invalide : refusé, rien ne change.
	b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"DisqueTest"}, "autres": {"a\x01b"}, "machine": {"x y"}, "code": {b.code(secret)}})
	if s, _ := alertes.LireSauf(t.Context(), b.c.db); len(s["DisqueTest"]) != 3 {
		t.Errorf("nom invalide accepté : %v", s)
	}
	// Règle d'un modèle : la liste est acceptée aussi.
	if code, _, _ = b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"ModeleTest"}, "machine": {"web1"}, "code": {b.code(secret)}}); code != http.StatusSeeOther {
		t.Errorf("règle de modèle : %d", code)
	}
	// Liste et page de la règle : « Sauf : … » ; filtre « avec exclusions ».
	_, corps, _ = b.get(cl, "/rules?f=sauf")
	if !strings.Contains(corps, "Sauf :") || !strings.Contains(corps, "sonde-x") || !strings.Contains(corps, "ModeleTest") || strings.Contains(corps, "/rules/edit/ChargeTest") {
		t.Error("filtre avec exclusions")
	}
	if _, corps, _ = b.get(cl, "/rules/edit/DisqueTest"); !strings.Contains(corps, "<code>pbs</code>") {
		t.Error("page de la règle : liste absente")
	}
	// Historique des modifications de la règle : ligne d'audit.
	if _, corps, _ = b.get(cl, "/rules/history?regle=DisqueTest"); !strings.Contains(corps, "Machines exclues") {
		t.Error("historique : exclusion absente")
	}
	// Groupe entier : proposé en suggestion, accepté, montré en clair.
	if _, corps, _ = b.get(cl, "/rules/except/ModeleTest"); !strings.Contains(corps, `<option value="groupe:sauvegarde" label="groupe sauvegarde : 1 machine, et celles ajoutées plus tard">`) {
		t.Error("suggestion du groupe absente")
	}
	b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"ModeleTest"}, "machine": {"web1"}, "autres": {"groupe:sauvegarde"}, "code": {b.code(secret)}})
	if s, _ := alertes.LireSauf(t.Context(), b.c.db); strings.Join(s["ModeleTest"], ",") != "groupe:sauvegarde,web1" {
		t.Errorf("groupe : %v", s)
	}
	if _, corps, _ = b.get(cl, "/rules?q=ModeleTest"); !strings.Contains(corps, "Sauf : groupe sauvegarde, web1") {
		t.Error("liste : groupe pas en clair")
	}
	if _, corps, _ = b.get(cl, "/rules/except/ModeleTest"); !strings.Contains(corps, `value="groupe:sauvegarde" checked> groupe sauvegarde (1 machine)`) {
		t.Error("page : groupe exclu pas en clair")
	}
	// Tout décocher : plus rien.
	b.post(cl, "/rules/except", url.Values{"csrf": {csrf}, "nom": {"DisqueTest"}, "code": {b.code(secret)}})
	if s, _ := alertes.LireSauf(t.Context(), b.c.db); len(s["DisqueTest"]) != 0 {
		t.Errorf("liste vidée : %v", s)
	}
}
