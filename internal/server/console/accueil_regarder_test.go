// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	essais "mirador-stack/internal/sondes"
)

// Vue d'ensemble (maquette validée le 22/11, SPEC § 120) : bandeau du plus
// grave, liste « À regarder », aperçu par site, ligne de pied ; le tableau
// du parc et la carte de chaleur complète masqués par défaut.
func TestAccueilARegarder(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "pve1")
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('nas-backup', 'approuvee', 'agent', 'maison', 1, 1)`)
	_, _ = b.c.db.Exec(`UPDATE machines SET maj_echec = '0.5.1 : pas de battement en 10 min, retour à 0.5.0' WHERE nom = 'pve1'`)
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, cree_le) VALUES ('nouvelle', 'en_attente', 1)`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	for _, attendu := range []string{
		`<div class="bandeau-accueil erreur">`, "<h2>1 machine ne répond plus</h2>",
		"<b>pve1 : mise à jour en échec</b>", "retour à 0.5.0",
		"<b>1 machine en attente d'approbation</b>", "<b>Aucun canal de notification</b>",
		`<a class="pastille apercu-erreur" href="/machines/nas-backup">`, "<h3>maison",
		`data-bloc="sondes"`, `data-bloc="certificats"`, "Aucun certificat suivi", `class="pied-accueil`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue d'ensemble : %q absent", attendu)
		}
	}
	// Pas trois fois la même chose (SPEC § 224.2) : la ligne « machine
	// muette » de « À regarder » est déjà dans le bandeau.
	if strings.Contains(corps, "<b>1 machine muette</b>") {
		t.Error("machine muette à la fois dans le bandeau et dans « À regarder »")
	}
	// Tuiles colorées comme Sondes et Certificats (SPEC § 224.3).
	if !strings.Contains(corps, `kpi-erreur" data-bloc="machines"`) {
		t.Error("tuile Machines sans bord rouge alors qu'une machine est muette")
	}
	// Masqués par défaut (ordinateur et téléphone), encore dans la page.
	for _, bloc := range []string{`data-parc data-bloc="parc"`, `data-bloc="chaleur"`} {
		i := strings.Index(corps, bloc)
		if i < 0 || !strings.Contains(corps[max(0, i-60):i], "cache-o cache-t") {
			t.Errorf("%s : pas masqué par défaut", bloc)
		}
	}
	// Sous-titre sans doublon avec le bandeau (retour du 22/11).
	if !strings.Contains(corps, "<p>1 site · mise à jour chaque minute</p>") || strings.Contains(corps, "3 machines ·") || strings.Contains(corps, "sur 3 répondent") {
		t.Error("sous-titre de la vue d'ensemble")
	}
	// Plus de case « Notifications » (dans la ligne du bas).
	if strings.Contains(corps, `data-bloc="notifications"`) {
		t.Error("case Notifications encore là")
	}
}

// Bandeau « Tout va bien » : rien qui répète la case Machines (retour du
// 22/11 : « Toujours doublon »).
func TestBandeauToutVaBien(t *testing.T) {
	b := nouveauBanc(t)
	d := &donneesAccueil{Machines: 5, SauvegardeOK: true, Canaux: []notif.EtatCanal{{}}}
	r := b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Classe != "ok" || r.Bandeau.Texte != "rien à regarder pour l'instant" {
		t.Errorf("bandeau : %+v", r.Bandeau)
	}
	// Infos et points sans urgence comptés à part (SPEC § 127).
	d.Nouveautes = 2
	r = b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Classe != "ok" || r.Bandeau.Texte != "1 info (éléments à valider)" {
		t.Errorf("bandeau avec une info : %+v", r.Bandeau)
	}
	d.Parc = []ligneParc{{Nom: "web1", PaquetsSecurite: 3}}
	r = b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Classe != "ok" || r.Bandeau.Texte != "1 point sans urgence plus bas (paquets de sécurité) · 1 info (éléments à valider)" {
		t.Errorf("bandeau avec un point et une info : %+v", r.Bandeau)
	}
}

// Retour du 25/11 (SPEC § 127) : plus de « Tout va bien » avec des
// avertissements en cours ou une pastille orange ou rouge.
func TestBandeauAvertissements(t *testing.T) {
	b := nouveauBanc(t)
	d := &donneesAccueil{Machines: 2, SauvegardeOK: true, Canaux: []notif.EtatCanal{{}}, Avertissements: 2,
		Alertes: []resumeAlerte{{Regle: "LinuxServiceEnEchec", Gravite: "warning", Machine: "vps-web", Etat: "active"},
			{Regle: "DisqueBientotPlein", Gravite: "warning", Machine: "nas", Etat: "active"}}}
	r := b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Classe != "attention" || r.Bandeau.Titre != "2 avertissements en cours" ||
		!strings.Contains(r.Bandeau.Texte, "(vps-web)") || !strings.Contains(r.Bandeau.Texte, "(nas)") || r.Bandeau.Lien != "/alerts" {
		t.Errorf("avertissements : %+v", r.Bandeau)
	}
	// Machine rouge (alerte critique prise en charge) : « 1 machine à regarder ».
	d.Avertissements, d.Alertes = 0, nil
	d.Parc = []ligneParc{{Nom: "pve1", ClasseEtat: "erreur"}, {Nom: "web1"}}
	d.Prises = []resumeAlerte{{Regle: "Muet", Gravite: "critical", Machine: "pve1", Etat: "active"}}
	r = b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Classe != "attention" || r.Bandeau.Titre != "1 machine à regarder" ||
		r.Bandeau.Texte != "pve1 : 1 alerte prise en charge" || r.Bandeau.Lien != "/machines/pve1#activite" {
		t.Errorf("machine à regarder : %+v", r.Bandeau)
	}
	// Retour du 26/11 : disque bientôt plein ; le bandeau dit pourquoi et
	// « Voir » mène aux graphiques Disques de la machine.
	d.Prises = nil
	d.Parc = []ligneParc{{Nom: "sup", ClasseEtat: "ok", PleinDans: "plein dans 13 j"}, {Nom: "web1", ClasseEtat: "ok"}}
	r = b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant())
	if r.Bandeau.Texte != "sup : disque plein dans 13 j" || r.Bandeau.Lien != "/machines/sup#r-disques" || r.Bandeau.Action != "Voir sup" {
		t.Errorf("disque : %+v", r.Bandeau)
	}
	var disque *aRegarder
	for i := range r.Regarder {
		if r.Regarder[i].Court == "disque" {
			disque = &r.Regarder[i]
		}
	}
	if disque == nil || disque.Lien != "/machines/sup#r-disques" {
		t.Errorf("« À regarder » disque : %+v", disque)
	}
}

// Retour du 26/11 : certificat lu par un agent : « Voir » mène au tableau
// des certificats de sa machine, pas à la page Sondes.
func TestCaseCertificatLien(t *testing.T) {
	b := nouveauBanc(t)
	fin := float64(b.h.maintenant().Add(16 * 24 * time.Hour).Unix())
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "ssl_cert_not_after_timestamp_seconds", "instance", "jellyfin", "path", "/etc/letsencrypt/live/x/cert.pem"}, constante(fin)},
	})
	c := b.c.caseCertificat(context.Background(), b.h.maintenant())
	if !c.Connu || c.Machine != "jellyfin" || c.Lien != "/dashboards/certificats-tls?instance=jellyfin" || c.Classe != "attention" {
		t.Errorf("certificat : %+v", c)
	}
}

// SPEC § 449 : une machine dont tout est acquitté ne reste pas « à regarder » ;
// alerte critique, alerte pas acquittée ou disque plein : si.
func TestBandeauToutAcquitte(t *testing.T) {
	b := nouveauBanc(t)
	prise := func(m, g string) resumeAlerte {
		return resumeAlerte{Machine: m, Gravite: g, Etat: "active", Acquittee: true}
	}
	d := &donneesAccueil{Machines: 3, SauvegardeOK: true, Canaux: []notif.EtatCanal{{}},
		Parc:   []ligneParc{{Nom: "a", ClasseEtat: "ok", Prises: 1}, {Nom: "b", ClasseEtat: "ok", Prises: 1}, {Nom: "c", ClasseEtat: "ok"}},
		Prises: []resumeAlerte{prise("a", "info"), prise("b", "warning")}}
	voir := func(classe, titre, texte string) {
		t.Helper()
		r := b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant()).Bandeau
		if r.Classe != classe || r.Titre != titre || r.Texte != texte {
			t.Errorf("%+v", r)
		}
	}
	voir("ok", "Rien à traiter", "2 alertes prises en charge")
	for _, p := range b.c.regarderAccueil(context.Background(), d, nil, b.h.maintenant()).Apercu[0].Machines {
		if p.Point != "ok" || p.Prises != 1 && p.Nom != "c" {
			t.Errorf("aperçu : %+v", p)
		}
	}
	d.Parc[1].ClasseEtat, d.Parc[1].Alertes = "attention", 2 // deux de plus, pas acquittées
	voir("attention", "1 machine à regarder", "b : 2 alertes en cours")
	d.Parc[1] = ligneParc{Nom: "b", ClasseEtat: "erreur", Alertes: 1}
	d.Prises[1].Gravite = "critical"
	voir("attention", "1 machine à regarder", "b : 1 alerte prise en charge")
	d.Parc[1] = ligneParc{Nom: "b", ClasseEtat: "ok", Prises: 1, PleinDans: "plein dans 3 j"}
	voir("attention", "1 machine à regarder", "b : disque plein dans 3 j")
	// En sourdine : comptée ni d'un côté ni de l'autre.
	d.Parc[1] = ligneParc{Nom: "b", ClasseEtat: "attention", Alertes: 1}
	d.Prises[1].Sourdine = "silence"
	voir("attention", "1 machine à regarder", "b : 1 alerte en cours")
}

// Retour du 26/11 : raison et lien de chaque machine à regarder, de la
// plus grave à la moins grave.
func TestRaisonsMachines(t *testing.T) {
	d := &donneesAccueil{Parc: []ligneParc{
		{Nom: "a", Muette: true},
		{Nom: "b", ClasseEtat: "ok"},
		{Nom: "c", ClasseEtat: "attention", Alertes: 2, PleinDans: "plein dans 3 j"},
		{Nom: "d", ClasseEtat: "ok", PleinDans: "plein dans 13 j"},
		{Nom: "e", ClasseEtat: "ok"},
	}}
	rs := raisonsMachines(d, map[string]string{"b": "version refusée", "e": ""})
	attendu := []raisonMachine{
		{"a", "plus de données depuis plus de 5 min", "/machines/a"},
		{"b", "mise à jour de l'agent en échec", "/machines/b#maj"},
		{"c", "2 alertes en cours", "/machines/c#activite"},
		{"d", "disque plein dans 13 j", "/machines/d#r-disques"},
	}
	if len(rs) != len(attendu) {
		t.Fatalf("%d machines : %+v", len(rs), rs)
	}
	for i := range attendu {
		if rs[i] != attendu[i] {
			t.Errorf("%d : %+v, attendu %+v", i, rs[i], attendu[i])
		}
	}
}

// Retour du 04/12 : une sonde supprimée ne compte plus dans les cases
// « Sondes » et « Certificat » de la vue d'ensemble, même si ses dernières
// valeurs sont encore lisibles (10 min pour les sondes, 1 h pour le certificat).
func TestCasesSondesSansSondeSupprimee(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	proche := float64(m.Add(3 * 24 * time.Hour).Unix())
	loin := float64(m.Add(60 * 24 * time.Hour).Unix())
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_sonde_succes", "instance", "mirador-server", "sonde", "Gardee"}, constante(1)},
		{[]string{"__name__", "mirador_sonde_succes", "instance", "mirador-server", "sonde", "Supprimee"}, constante(0)},
		{[]string{"__name__", "mirador_sonde_certificat_fin_timestamp_seconds", "instance", "mirador-server", "sonde", "Gardee"}, constante(loin)},
		{[]string{"__name__", "mirador_sonde_certificat_fin_timestamp_seconds", "instance", "mirador-server", "sonde", "Supprimee"}, constante(proche)},
	})
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{
		{Nom: "Gardee", Type: essais.HTTP, Cible: "https://a.exemple.fr/", Depuis: "serveur"},
		{Nom: "Supprimee", Type: essais.HTTP, Cible: "https://b.exemple.fr/", Depuis: "serveur"},
	}, "test", m); err != nil {
		t.Fatal(err)
	}
	if s := b.c.casesSondes(ctx, m); s.Total != 2 || s.Echecs == "" {
		t.Fatalf("avant suppression : %+v", s)
	}
	if c := b.c.caseCertificat(ctx, m); c.Nom != "Supprimee" {
		t.Fatalf("avant suppression, certificat : %+v", c)
	}
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{
		{Nom: "Gardee", Type: essais.HTTP, Cible: "https://a.exemple.fr/", Depuis: "serveur"},
	}, "test", m); err != nil {
		t.Fatal(err)
	}
	if s := b.c.casesSondes(ctx, m); s.Total != 1 || s.OK != 1 || s.Echecs != "" {
		t.Errorf("après suppression : %+v", s)
	}
	if c := b.c.caseCertificat(ctx, m); c.Nom != "Gardee" {
		t.Errorf("après suppression, certificat : %+v", c)
	}
}
