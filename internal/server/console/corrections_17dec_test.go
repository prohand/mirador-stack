// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
)

// Tests des corrections de la revue du 17/12.

// 1. NetFlow d'un collecteur : les quatre actions demandent le code 2FA
// quand le mode administration est fermé (elles passaient sans code).
func TestNetFlowDemandeCode2FA(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, capacites) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 'collecteur,sondes,netflow'),
		('fw', 'approuvee', 'agent', 1, '')`)
	idC, _ := flotte.IDMachine(ctx, b.c.db, "collecteur-lan")
	idF, _ := flotte.IDMachine(ctx, b.c.db, "fw")
	_ = flotte.RattacherEquipement(ctx, b.c.db, idC, idF, "admin", time.Now())
	csrf := b.csrf(c, "/machines")
	poster := func(v url.Values) {
		v.Set("csrf", csrf)
		b.post(c, "/machines/collecteur-lan", v)
	}
	netflow := func() (ecoute string, n int) {
		cfg, err := flotte.ConfigEffective(ctx, b.c.db, idC)
		if err != nil || cfg.Collecteur == nil || cfg.Collecteur.NetFlow == nil {
			return "", 0
		}
		return cfg.Collecteur.NetFlow.Ecoute, len(cfg.Collecteur.NetFlow.Exportateurs)
	}
	fermerModeAdmin := func() { b.h.avancer(DureeModeAdmin + time.Minute) }

	fermerModeAdmin()
	poster(url.Values{"action": {"netflow"}, "ecoute": {"192.168.1.10"}})
	if e, _ := netflow(); e != "" {
		t.Fatalf("écoute NetFlow posée sans code 2FA : %q", e)
	}
	poster(url.Values{"action": {"netflow"}, "ecoute": {"192.168.1.10"}, "code": {b.code(secret)}})
	if e, _ := netflow(); e != "192.168.1.10:2055" {
		t.Fatalf("écoute NetFlow avec code : %q", e)
	}
	fermerModeAdmin()
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"192.168.1.1"}, "machine": {"fw"}})
	if _, n := netflow(); n != 0 {
		t.Fatal("exportateur ajouté sans code 2FA")
	}
	poster(url.Values{"action": {"exportateur_ajouter"}, "exportateur_adresse": {"192.168.1.1"}, "machine": {"fw"}, "code": {b.code(secret)}})
	if _, n := netflow(); n != 1 {
		t.Fatalf("exportateur avec code : %d", n)
	}
	fermerModeAdmin()
	poster(url.Values{"action": {"exportateur_retirer"}, "exportateur_adresse": {"192.168.1.1"}})
	if _, n := netflow(); n != 1 {
		t.Fatal("exportateur retiré sans code 2FA")
	}
	poster(url.Values{"action": {"netflow_retirer"}})
	if e, _ := netflow(); e == "" {
		t.Fatal("NetFlow arrêté sans code 2FA")
	}
}

// 2. Flux en direct : même règle que les pages. Une session de connexion
// unique d'un compte lecture sans 2FA (acceptée par les pages) n'est plus
// coupée ; elle l'est quand le compte passe admin.
func TestFluxSessionConnexionUniqueSansDeuxFA(t *testing.T) {
	b := nouveauBanc(t)
	i := nouvelIdP(t, b.h.maintenant)
	b.premierAdmin("admin", mdpAdmin)
	b.reglerSSO(i)
	lea := b.client()
	if code, _, loc := b.connexionSSO(lea, i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "lea"}); code != http.StatusSeeOther || loc != "/" {
		t.Fatalf("connexion unique : %d %s", code, loc)
	}
	s := b.sessionDuClient(lea)
	if s == nil || !s.ParOIDC {
		t.Fatalf("session de connexion unique : %+v", s)
	}
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "lea"); u.TOTP != "" {
		t.Fatal("le compte de connexion unique a une 2FA : test sans objet")
	}
	q := &req{s: s, r: httptest.NewRequest(http.MethodGet, "/logs/stream", nil)}
	if code, _, _ := b.get(lea, "/machines"); code != http.StatusOK {
		t.Fatalf("page refusée à la session de connexion unique : %d", code)
	}
	if !b.c.fluxValable(q) {
		t.Error("flux coupé pour une session acceptée par les pages")
	}
	// Compte passé admin : session refusée partout.
	if _, err := b.db.Exec(`UPDATE utilisateurs SET role = 'admin' WHERE nom = 'lea'`); err != nil {
		t.Fatal(err)
	}
	b.c.oublierComptes()
	if b.c.fluxValable(q) {
		t.Error("flux gardé pour une session de connexion unique d'un compte passé admin")
	}
}

// 3. Cache des requêtes instantanées : une heure passée n'est plus servie
// avec le résultat de maintenant (ni l'inverse).
func TestCacheInstantHeurePassee(t *testing.T) {
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m := time.Now().Truncate(time.Second)
	avant := m.Add(-2 * time.Hour)
	app := db.Appender(context.Background())
	_, _ = app.Append(0, labels.FromStrings("__name__", "essai_valeur", "instance", "web1"), avant.UnixMilli(), 1)
	_, _ = app.Append(0, labels.FromStrings("__name__", "essai_valeur", "instance", "web1"), m.Add(-30*time.Second).UnixMilli(), 2)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	horloge := m
	c := &Console{lecteur: alertes.NouveauLecteur(db, nil), cache: cacheRequetes{tout: map[string]entreeRequete{}},
		opt: Options{Maintenant: func() time.Time { return horloge }}}
	valeur := func(t0 time.Time) float64 {
		ech, err := c.instant(context.Background(), `essai_valeur`, t0)
		if err != nil || len(ech) != 1 {
			t.Fatalf("requête à %v : %v %v", t0, ech, err)
		}
		return ech[0].Valeur
	}
	if v := valeur(m); v != 2 {
		t.Fatalf("maintenant : %v, 2 attendu", v)
	}
	if v := valeur(avant); v != 1 {
		t.Errorf("il y a 2 h (après une requête de maintenant) : %v, 1 attendu", v)
	}
	// Une heure passée reste en cache 20 s (horloge réelle), puis expire.
	if n := len(c.cache.tout); n != 2 {
		t.Errorf("entrées du cache : %d, 2 attendues", n)
	}
	cleAvant := "essai_valeur\x00@" + strconv.FormatInt(avant.Unix(), 10)
	if e, ok := c.cache.tout[cleAvant]; !ok || !e.expire.Equal(m.Add(dureeCacheRequete)) {
		t.Errorf("expiration de l'heure passée : %v (%v), maintenant + 20 s attendu", e.expire, ok)
	}
	// Quelques secondes plus tard, « maintenant » partage encore le calcul.
	horloge = m.Add(5 * time.Second)
	if v := valeur(horloge); v != 2 {
		t.Errorf("5 s plus tard : %v", v)
	}
	if n := len(c.cache.tout); n != 2 {
		t.Errorf("requête proche de maintenant non partagée : %d entrées", n)
	}
}

// 4. Mot de passe changé sur un appareil de confiance : il le reste
// (cookie daté, ligne en base sous la nouvelle empreinte et la nouvelle
// génération), et la session survit au redémarrage.
func TestConfianceGardeeApresMotDePasse(t *testing.T) {
	b := nouveauBanc(t)
	_, secret := b.premierAdmin("admin", mdpAdmin)
	c, _ := b.connecterConfiance("admin", mdpAdmin, secret)
	nouveau := "une autre longue phrase de passe"
	_, _, h := b.post(c, "/account/password", url.Values{"csrf": {b.csrf(c, "/account")}, "actuel": {mdpAdmin},
		"nouveau": {nouveau}, "nouveau2": {nouveau}, "code": {b.code(secret)}})
	var ck string
	for _, v := range h.Values("Set-Cookie") {
		if strings.HasPrefix(v, auth.NomCookie+"=") {
			ck = v
		}
	}
	if ck == "" {
		t.Fatal("pas de nouveau cookie après le changement de mot de passe")
	}
	if !strings.Contains(ck, "Max-Age=") {
		t.Errorf("« Rester connecté » perdu : cookie sans durée : %s", ck)
	}
	valeur := strings.TrimPrefix(strings.SplitN(ck, ";", 2)[0], auth.NomCookie+"=")
	var empreinte string
	var generation int64
	if b.nbAppareils() != 1 {
		t.Fatalf("appareils de confiance : %d, 1 attendu", b.nbAppareils())
	}
	_ = b.db.QueryRow(`SELECT empreinte, generation FROM appareils_confiance`).Scan(&empreinte, &generation)
	u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin")
	if empreinte != auth.EmpreinteDe(valeur) || generation != u.Generation {
		t.Errorf("ligne de confiance périmée (empreinte ou génération %d, compte %d)", generation, u.Generation)
	}
	// « Redémarrage » : la session revient du disque.
	b.c.sessions = auth.NouveauMagasin()
	if code, _, _ := b.get(c, "/"); code != http.StatusOK {
		t.Errorf("appareil de confiance après changement de mot de passe et redémarrage : %d", code)
	}
}

// 5. Compte limité : l'incident n'est montré sur la fiche d'une alerte que
// si toutes ses alertes sont dans le périmètre.
func TestIncidentHorsPerimetre(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	for _, x := range [][3]string{{"web1", "paris", "web"}, {"db9", "paris", "bdd"}} {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', ?, ?, 1, ?)`,
			x[0], x[1], x[2], m.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	// Un même service relie les deux machines : leurs alertes forment un incident.
	if err := servicesmetier.Enregistrer(ctx, b.db, []servicesmetier.Service{{Nom: "boutique", Composants: []servicesmetier.Composant{
		{Sorte: "machine", Nom: "web1"}, {Sorte: "machine", Nom: "db9"}}}}, "test", "", m); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for i, n := range []string{"db9", "web1"} {
		debut := m.Add(-2*time.Hour + time.Duration(i)*time.Minute)
		r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('CpuEleve', ?, 'warning', 'resolue', ?, ?, ?)`,
			`{"alertname":"CpuEleve","instance":"`+n+`"}`, debut.UnixMilli(), debut.UnixMilli(), m.Add(-time.Hour).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		ids[n], _ = r.LastInsertId()
	}
	lienIncident := `href="/incidents/` + strconv.FormatInt(ids["db9"], 10) + `"`
	page := "/alerts/" + strconv.FormatInt(ids["web1"], 10)

	adm, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(adm, page); !strings.Contains(corps, lienIncident) {
		t.Fatal("incident absent pour l'admin : test sans objet")
	}
	// lea : lecture, limitée au groupe web (web1 seulement).
	if err := auth.CreerUtilisateur(ctx, b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", m); err != nil {
		t.Fatal(err)
	}
	if err := auth.DefinirPerimetre(ctx, b.db, "lea", "groupe:web", "test", "", m); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, c2fa, _ := b.get(lea, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, c2fa), " ", "")
	b.post(lea, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, c2fa)}, "code": {b.code(sl)}})
	code, corps, _ := b.get(lea, page)
	if code != http.StatusOK {
		t.Fatalf("alerte du périmètre : %d", code)
	}
	if strings.Contains(corps, lienIncident) || strings.Contains(corps, "boutique") {
		t.Error("incident avec une machine hors périmètre montré à un compte limité")
	}
}

// 6. Gros téléchargement (sauvegarde, MSI) : un client lent reçoit tout,
// malgré le délai d'écriture du serveur (60 s en vrai, 300 ms ici).
func TestEnvoyerFichierClientLent(t *testing.T) {
	contenu := bytes.Repeat([]byte("mirador-"), 4<<20) // 32 Mio : plus que les tampons du système
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envoyerFichier(w, r, "sauvegarde.tar", time.Now(), bytes.NewReader(contenu))
	}))
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	tampon := make([]byte, 512<<10)
	total := 0
	for {
		n, err := io.ReadFull(resp.Body, tampon)
		total += n
		if err != nil {
			break
		}
		time.Sleep(20 * time.Millisecond) // client lent : environ 1,3 s en tout
	}
	if total != len(contenu) {
		t.Fatalf("fichier tronqué : %d octets reçus sur %d", total, len(contenu))
	}
}
