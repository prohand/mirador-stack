// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Pages de maintenance en anglais (SPEC § 159) : mises à jour des agents
// et du serveur, sauvegardes, conservation, certificats. Les menus et
// onglets (autres fichiers) ne sont pas vérifiés ici.
func TestAnglaisMaintenance(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, _, _ = b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/updates"}})
	pages := map[string]struct{ anglais, francais []string }{
		"/updates": {
			[]string{"</span>Agent updates</h1>", "Fleet version", "Import from GitHub", "Public signing key", "Kept versions"},
			[]string{"</span>Mises à jour des agents", "Version du parc", "Clé publique de signature", "Enregistrer"}},
		"/settings/server": {
			[]string{"</span>Server update</h1>", "Installed version", "Latest published version"},
			[]string{"</span>Mise à jour du serveur", "Version installée"}},
		"/settings/backups": {
			[]string{"</span>Mirador backup</h1>", "Local folder", "Schedule", "Every day", "Restore default values"},
			[]string{"</span>Sauvegarde", "Dossier local", "Planification", "Valeurs par défaut"}},
		"/settings/retention": {
			[]string{"</span>Data retention</h1>", "Durations and caps", "Raw metrics", "1 day", "Expected: not measured yet"},
			[]string{"</span>Conservation des données", "Durées et plafonds", "Métriques brutes", "1 jour"}},
		"/settings/certificates": {
			[]string{"</span>Certificates</h1>", "Collector certificates", "Domains page", "DNS provider"},
			[]string{"</span>Certificats", "page Domaines", "Fournisseur DNS"}},
	}
	for chemin, p := range pages {
		_, c, _ := b.get(cl, chemin)
		for _, attendu := range p.anglais {
			if !strings.Contains(c, attendu) {
				t.Errorf("%s : %q absent", chemin, attendu)
			}
		}
		for _, reste := range p.francais {
			if strings.Contains(c, reste) {
				t.Errorf("%s : %q encore en français", chemin, reste)
			}
		}
	}
}

// Textes calculés par le serveur (prévision de la conservation, avancement
// d'un certificat, état écrit par le service du VPS) : traduits à
// l'affichage, valeurs comprises.
func TestAnglaisMaintenanceMessages(t *testing.T) {
	for fr, en := range map[string]string{
		"demande refusée : 0.6.1 n'est pas plus récente que 0.6.2 (installée)": "request refused: 0.6.1 is not newer than 0.6.2 (installed)",
		"1 échec dans la vague « Groupe « web » »":                             "1 failure in wave \"Group \"web\"\"",
		"Dernière mise à jour en échec":                                        "Last update failed",
	} {
		if got := i18n.Message(i18n.EN, fr); got != en {
			t.Errorf("Message(%q) = %q, attendu %q", fr, got, en)
		}
	}
	// Prévision et durées de la conservation : français inchangé.
	j := alertes.Duree(24 * time.Hour)
	k := carteConservation{ParJour: 300 << 20, Duree: 30 * j, Plafond: 1 << 30}
	if _, fr := prevision(k.ParJour, k.Duree, k.Plafond); k.PrevuDans("fr") != fr || !strings.HasPrefix(fr, "Prévu : ") {
		t.Errorf("prévision française changée : %q", k.PrevuDans("fr"))
	}
	if en := k.PrevuDans("en"); !strings.HasPrefix(en, "Expected: 1.0 GB (30 d × 300.0 MB = ") || !strings.HasSuffix(en, " d kept)") {
		t.Errorf("prévision anglaise : %q", en)
	}
	opts := optionsDuree(joursAgrege, alertes.Duree(45*24*time.Hour))
	if opts[0].TexteDans("fr") != "7 jours" || opts[0].TexteDans("en") != "7 days" {
		t.Errorf("option : %q / %q", opts[0].TexteDans("fr"), opts[0].TexteDans("en"))
	}
	for _, o := range opts {
		if o.Choisie && (o.TexteDans("fr") != o.Texte || o.TexteDans("en") != "45 d (current setting)") {
			t.Errorf("valeur actuelle : %q / %q", o.TexteDans("fr"), o.TexteDans("en"))
		}
	}
	if (carteConservation{Garde: "7 j"}).GardeDans("en") != "7 d" {
		t.Error("âge de la donnée la plus ancienne non traduit")
	}
	// Avancement d'un certificat : français inchangé, anglais traduit.
	b := nouveauBanc(t)
	s := vueSyslog{}
	r := reglagesCertificats{}
	fr := b.c.avancementCertificat(t.Context(), "collecteur-lan", s, r, b.h.maintenant())
	en := b.c.avancementCertificatL(t.Context(), i18n.EN, "collecteur-lan", s, r, b.h.maintenant())
	if fr.Etapes[0].Titre != "Compte DNS" || fr.Resume != "Syslog pas réglé" {
		t.Errorf("français changé : %q %q", fr.Etapes[0].Titre, fr.Resume)
	}
	if en.Etapes[0].Titre != "DNS account" || en.Resume != "Syslog not set up" || !strings.HasPrefix(en.Etapes[0].Detail, "to set up once") {
		t.Errorf("anglais : %q %q %q", en.Etapes[0].Titre, en.Resume, en.Etapes[0].Detail)
	}
}
