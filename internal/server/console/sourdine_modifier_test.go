// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/notif"
)

// Cible sans PromQL (SPEC § 215) : sélecteur fabriqué, relu dans les
// listes ; ce qui ne s'y écrit pas reste en mode avancé.
func TestCibleSimple(t *testing.T) {
	for _, c := range []struct {
		s          cibleSimple
		sel, cible string
	}{
		{cibleSimple{Regle: "Inhabituel", Machines: []string{"pbs"}, EtqNom: "mesure", EtqValeur: "réseau"},
			`{alertname="Inhabituel", instance="pbs", mesure="réseau"}`, `{alertname="Inhabituel", instance="pbs", mesure="réseau"}`},
		{cibleSimple{Regle: "Inhabituel", Machines: []string{"pbs", "srv.lan", "a+b"}},
			`{alertname="Inhabituel", instance=~"pbs|srv\\.lan|a\\+b"}`, `{alertname="Inhabituel", instance=~"pbs|srv\\.lan|a\\+b"}`},
		{cibleSimple{Machines: []string{"pve1"}}, `{instance="pve1"}`, "machine:pve1"},
		{cibleSimple{Regle: "CpuEleve"}, `{alertname="CpuEleve"}`, `{alertname="CpuEleve"}`},
	} {
		sel, err := c.s.Selecteur()
		if err != nil || sel != c.sel {
			t.Errorf("%+v : sélecteur %q (%v), attendu %q", c.s, sel, err, c.sel)
		}
		cible, err := c.s.Cible()
		if err != nil || cible != c.cible {
			t.Errorf("%+v : cible %q (%v), attendu %q", c.s, cible, err, c.cible)
		}
		// Relu tel quel dans les listes.
		for _, texte := range []string{sel, cible} {
			r, ok := decomposerCible(texte)
			if !ok || r.Regle != c.s.Regle || strings.Join(r.Machines, ",") != strings.Join(c.s.Machines, ",") ||
				r.EtqNom != c.s.EtqNom || r.EtqValeur != c.s.EtqValeur {
				t.Errorf("%q relu : %+v %v", texte, r, ok)
			}
		}
	}
	// Site ou groupe entier (SPEC § 216) : une puce, gardé tel quel pour
	// une maintenance (il suit le parc).
	for _, texte := range []string{"groupe:proxmox", "site:bureau"} {
		r, ok := decomposerCible(texte)
		if cible, err := r.Cible(); !ok || err != nil || cible != texte {
			t.Errorf("%q : relu %+v %v, cible %q %v", texte, r, ok, cible, err)
		}
	}
	// Rien de choisi, ou nom d'étiquette faux : refusé.
	if _, err := (cibleSimple{}).Selecteur(); err != errCibleVide {
		t.Errorf("cible vide : %v", err)
	}
	if _, err := (cibleSimple{EtqNom: "a b", EtqValeur: "x"}).Selecteur(); err == nil {
		t.Error("nom d'étiquette « a b » accepté")
	}
	// Mode avancé : vraie expression, groupe, site, deux étiquettes en plus.
	for _, texte := range []string{`{instance=~"vm-.*"}`, `{mountpoint="/", device="sda1"}`, `{instance!="pve1"}`, "site:", "env:prod"} {
		if _, ok := decomposerCible(texte); ok {
			t.Errorf("%q relu dans les listes", texte)
		}
	}
}

// « Jusqu'à » à la place de la durée (SPEC § 215).
func TestLireFenetre(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	val := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if d0, d, err := lireFenetre(val(map[string]string{"duree": "4h"}), t0); err != nil || !d0.Equal(t0) || d != 4*time.Hour {
		t.Errorf("durée : %v %v %v", d0, d, err)
	}
	fin := t0.Add(30 * time.Hour).In(fuseau.Load()).Format(formatChamp)
	if _, d, err := lireFenetre(val(map[string]string{"duree": "1h", "fin": fin}), t0); err != nil || d != 30*time.Hour {
		t.Errorf("« jusqu'à » prioritaire : %v %v", d, err)
	}
	avant := t0.Add(-time.Hour).In(fuseau.Load()).Format(formatChamp)
	if _, _, err := lireFenetre(val(map[string]string{"fin": avant}), t0); err == nil {
		t.Error("fin avant le début acceptée")
	}
	if _, _, err := lireFenetre(val(map[string]string{}), t0); err == nil {
		t.Error("ni durée ni fin acceptées")
	}
}

// Page « Silences et maintenances » (SPEC § 215) : poser avec les listes,
// modifier (formulaire prérempli), aperçu, préremplissage depuis une
// alerte, code 2FA comme à la création.
func TestSourdineModifier(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	csrf := b.csrf(c, "/mute")

	// Silence posé avec les listes : le serveur fabrique le sélecteur.
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"silence"}, "mode_cible": {"simple"}, "c_regle": {"Inhabituel"},
		"c_machines": {"pbs", "proxmoxbackup"}, "c_etq": {"mesure"}, "c_val": {"réseau"}, "duree": {"2h"}})
	ss, _ := notif.ListerSilences(ctx, b.db, false, b.h.maintenant())
	if len(ss) != 1 || ss[0].Selecteur != `{alertname="Inhabituel", instance=~"pbs|proxmoxbackup", mesure="réseau"}` {
		t.Fatalf("silence posé : %+v", ss)
	}
	sid := strconv.FormatInt(ss[0].ID, 10)

	// Formulaire de modification prérempli.
	_, corps, _ := b.get(c, "/mute?modifier=silence:"+sid)
	for _, attendu := range []string{"Modifier le silence n° " + sid, `value="silence_modifier"`, `<option value="Inhabituel" selected>Inhabituel pour cette heure-ci</option>`,
		`name="c_machines" value="pbs" checked`, `name="c_machines" value="proxmoxbackup" checked`, `name="c_val" maxlength="200" value="réseau"`,
		`class="en-modification"`, "Enregistrer les modifications"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modification du silence : %q absent\n%s", attendu, extrait(corps, "Nouveau silence"))
		}
	}
	// Modifié avec une date de fin : 30 h, donc code 2FA demandé (mode
	// administration fermé) ; avec le code, accepté.
	fin := b.h.maintenant().Add(30 * time.Hour).In(fuseau.Load()).Format(formatChamp)
	finLue, _ := time.ParseInLocation(formatChamp, fin, fuseau.Load())
	modif := url.Values{"csrf": {csrf}, "action": {"silence_modifier"}, "id": {sid}, "mode_cible": {"simple"}, "c_regle": {"Inhabituel"},
		"c_machines": {"pbs"}, "c_etq": {"mesure"}, "c_val": {"réseau"}, "duree": {"2h"}, "fin": {fin}, "commentaire": {"vérification hebdo"}}
	b.quitterModeAdmin(c)
	b.post(c, "/mute", modif)
	if s, _ := notif.LireSilence(ctx, b.db, ss[0].ID, b.h.maintenant()); s.Commentaire != "" {
		t.Errorf("silence de 30 h modifié sans code : %+v", s)
	}
	modif.Set("code", b.code(secret))
	b.post(c, "/mute", modif)
	s, _ := notif.LireSilence(ctx, b.db, ss[0].ID, b.h.maintenant())
	if s.Selecteur != `{alertname="Inhabituel", instance="pbs", mesure="réseau"}` || s.Commentaire != "vérification hebdo" ||
		!s.Fin.Equal(finLue) {
		t.Errorf("silence modifié : %+v", s)
	}

	// Maintenance récurrente, puis modifiée : formulaire prérempli (jours,
	// heures), cible en mode avancé gardée.
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"maintenance"}, "mode_cible": {"avance"}, "cible": {"site:bureau"},
		"repeter": {"semaine"}, "jours": {"sam", "dim"}, "de": {"02:00"}, "a": {"05:30"}})
	ms, _ := notif.ListerMaintenances(ctx, b.db)
	if len(ms) != 1 || ms[0].Cible != "site:bureau" {
		t.Fatalf("maintenance : %+v", ms)
	}
	mid := strconv.FormatInt(ms[0].ID, 10)
	_, corps, _ = b.get(c, "/mute?modifier=maintenance:"+mid)
	for _, attendu := range []string{"Modifier la maintenance n° " + mid, `value="maintenance_modifier"`, `<option value="semaine" selected>`,
		`value="sam" checked`, `value="dim" checked`, `name="de" value="02:00"`, `name="a" value="05:30"`,
		`name="mode_cible" value="simple" checked`, `name="c_machines" value="site:bureau" checked`, "site bureau : 0 machine"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modification de la maintenance : %q absent\n%s", attendu, extrait(corps, "Modifier la maintenance"))
		}
	}
	// Mode administration fermé, sans code : refusé, retour au formulaire.
	vm := url.Values{"csrf": {csrf}, "action": {"maintenance_modifier"}, "id": {mid}, "mode_cible": {"simple"}, "c_machines": {"pbs"},
		"repeter": {"jour"}, "de": {"03:00"}, "a": {"04:00"}}
	b.quitterModeAdmin(c)
	if _, _, h := b.post(c, "/mute", vm); h.Get("Location") != "/mute?modifier=maintenance:"+mid {
		t.Errorf("refus : retour vers %q", h.Get("Location"))
	}
	if m, _ := notif.LireMaintenance(ctx, b.db, ms[0].ID); m.Cible != "site:bureau" {
		t.Errorf("maintenance modifiée sans code : %+v", m)
	}
	vm.Set("code", b.code(secret))
	b.post(c, "/mute", vm)
	if m, _ := notif.LireMaintenance(ctx, b.db, ms[0].ID); m.Cible != "machine:pbs" || m.Recurrence == nil || m.Recurrence.Rythme != "jour" {
		t.Errorf("maintenance modifiée : %+v", m)
	}

	// Inhibition et dépendance : bouton « Modifier », formulaire prérempli.
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"dependance"}, "enfant": {"machine:vm1"}, "parent": {"pve1"}})
	ds, _ := notif.ListerDependances(ctx, b.db)
	if len(ds) != 1 {
		t.Fatalf("dépendance : %+v", ds)
	}
	did := strconv.FormatInt(ds[0].ID, 10)
	_, corps, _ = b.get(c, "/mute")
	if !strings.Contains(corps, "/mute?modifier=dependance:"+did) || !strings.Contains(corps, "/mute?modifier=silence:"+sid) ||
		!strings.Contains(corps, "/mute?modifier=maintenance:"+mid) {
		t.Error("boutons « Modifier » absents")
	}
	_, corps, _ = b.get(c, "/mute?modifier=dependance:"+did)
	if !strings.Contains(corps, `value="dependance_modifier"`) || !strings.Contains(corps, `name="enfant_m" value="vm1" checked`) ||
		!strings.Contains(corps, `name="parent" value="pve1" checked`) || !strings.Contains(corps, `name="enfant" maxlength="16384" value=""`) {
		t.Errorf("modification de la dépendance :\n%s", extrait(corps, "Modifier la dépendance"))
	}
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"dependance_modifier"}, "id": {did}, "enfant_m": {"vm1"}, "parent": {"pve2"}, "code": {b.code(secret)}})
	if ds, _ := notif.ListerDependances(ctx, b.db); ds[0].Parent != "pve2" || ds[0].Enfant != "machine:vm1" {
		t.Errorf("dépendance modifiée : %+v", ds)
	}
	// Élément inconnu : message, page normale.
	if _, corps, _ := b.get(c, "/mute?modifier=silence:999"); !strings.Contains(corps, "lément introuvable") {
		t.Error("silence inconnu : pas de message")
	}

	// Aperçu : cible fabriquée (aucune alerte en cours dans ce banc).
	_, brut, _ := b.get(c, "/mute/preview?pour=maintenance&mode_cible=simple&c_regle=Inhabituel&c_machines=pbs&c_etq=mesure&c_val=r%C3%A9seau")
	var rep reponseApercu
	if err := json.Unmarshal([]byte(brut), &rep); err != nil || rep.Cible != `{alertname="Inhabituel", instance="pbs", mesure="réseau"}` ||
		rep.Erreur != "" || !strings.Contains(rep.Texte, "Aucune alerte en cours") {
		t.Errorf("aperçu : %v %s", err, brut)
	}
	rep = reponseApercu{}
	_, brut, _ = b.get(c, "/mute/preview?pour=silence&mode_cible=avance&selecteur=machine:pbs")
	if err := json.Unmarshal([]byte(brut), &rep); err != nil || rep.Erreur == "" {
		t.Errorf("aperçu d'un silence « machine:pbs » : %s", brut)
	}
	rep = reponseApercu{}
	_, brut, _ = b.get(c, "/mute/preview?pour=silence&mode_cible=simple")
	if err := json.Unmarshal([]byte(brut), &rep); err != nil || rep.Erreur != "" || !strings.Contains(rep.Texte, "Choisir une alerte") {
		t.Errorf("aperçu sans rien de choisi : %s", brut)
	}

	// Depuis une alerte : maintenance récurrente préremplie avec sa cible
	// (mesure comprise : « Inhabituel » vise une seule mesure).
	r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('Inhabituel',
		'{"alertname":"Inhabituel","instance":"proxmoxbackup","mesure":"réseau"}', 'info', 'active', ?, ?)`,
		b.h.maintenant().UnixMilli(), b.h.maintenant().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	ida, _ := r.LastInsertId()
	_, corps, _ = b.get(c, "/alerts/"+strconv.FormatInt(ida, 10))
	if !strings.Contains(corps, "/mute?alerte="+strconv.FormatInt(ida, 10)+"&amp;pour=maintenance#maintenance") {
		t.Error("lien « Maintenance récurrente… » absent de la page de l'alerte")
	}
	_, corps, _ = b.get(c, "/mute?alerte="+strconv.FormatInt(ida, 10)+"&pour=maintenance")
	i := strings.Index(corps, `id="maintenance" open`)
	if i < 0 {
		t.Fatalf("formulaire de maintenance pas ouvert :\n%s", extrait(corps, "Nouvelle maintenance"))
	}
	f := corps[i:]
	for _, attendu := range []string{`<option value="Inhabituel" selected>Inhabituel pour cette heure-ci</option>`, `name="c_machines" value="proxmoxbackup" checked`,
		`name="c_etq" maxlength="100" value="mesure"`, `<option value="semaine" selected>`, `name="mode_cible" value="simple" checked`} {
		if !strings.Contains(f, attendu) {
			t.Errorf("maintenance depuis l'alerte : %q absent", attendu)
		}
	}
}

// Menu « Silence ▾ » d'une ligne d'alerte (SPEC § 215) : liens vers une
// autre durée et une maintenance récurrente, préremplies d'après l'alerte.
func TestMenuSilenceLiens(t *testing.T) {
	b := nouveauBanc(t)
	d := donneesEnCours{Vue: "machine", Total: 1, Retour: "/alerts",
		Groupes: []groupeAlertes{{Titre: "pbs", Lien: "/machines/pbs", Gravites: []string{"info"}, Alertes: []vueAlerte{
			{resumeAlerte: resumeAlerte{ID: 7, Regle: "Inhabituel", Gravite: "info", Machine: "pbs", Etat: "active", Depuis: 1}},
		}}}}
	w := httptest.NewRecorder()
	b.c.pages.executer(w, http.StatusOK, "alertes-fragment", Page{CSRF: "jeton", Admin: true, D: d})
	for _, attendu := range []string{`href="/mute?alerte=7#silence"`, `href="/mute?alerte=7&amp;pour=maintenance#maintenance"`, "Maintenance récurrente…"} {
		if !strings.Contains(w.Body.String(), attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
}
