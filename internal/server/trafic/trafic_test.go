// SPDX-License-Identifier: GPL-3.0-or-later

package trafic

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ingestion"
)

// banc : base migrée, ingestion (tokens), récepteur derrière un vrai
// serveur HTTP de test.
type banc struct {
	t   *testing.T
	db  *sql.DB
	srv *httptest.Server
	rec *Recepteur
	mag *Magasin
	now time.Time
}

func nouveauBanc(t *testing.T) *banc {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(context.Background(), db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	b := &banc{t: t, db: db, mag: &Magasin{DB: db}, now: time.Now().Truncate(time.Minute)}
	ing := ingestion.Nouvelle(ingestion.Options{DB: db})
	b.rec = &Recepteur{Ingestion: ing, Magasin: b.mag, Journal: slog.New(slog.DiscardHandler)}
	m := http.NewServeMux()
	b.rec.Routes(m)
	b.srv = httptest.NewServer(m)
	t.Cleanup(b.srv.Close)
	return b
}

// machine : token d'une machine (type agent ou collecteur).
func (b *banc) machine(nom, typ string) (string, int64) {
	b.t.Helper()
	ctx := context.Background()
	tok, err := flotte.TokenManuel(ctx, b.db, nom, "test", b.now)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE machines SET type = ? WHERE nom = ?`, typ, nom); err != nil {
		b.t.Fatal(err)
	}
	id, err := flotte.IDMachine(ctx, b.db, nom)
	if err != nil {
		b.t.Fatal(err)
	}
	return tok, id
}

func (b *banc) equipement(nom string, collecteur int64, site string) int64 {
	b.t.Helper()
	ctx := context.Background()
	if err := flotte.CreerEquipement(ctx, b.db, nom, collecteur, "test", b.now); err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE machines SET site = ? WHERE nom = ?`, site, nom); err != nil {
		b.t.Fatal(err)
	}
	id, _ := flotte.IDMachine(ctx, b.db, nom)
	return id
}

func (b *banc) envoyer(token string, corps []byte) (int, string) {
	b.t.Helper()
	r, _ := http.NewRequest(http.MethodPost, b.srv.URL+protocole.CheminTrafic, bytes.NewReader(corps))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	brut, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(brut)
}

func resume(debut time.Time, exportateur string, lignes ...protocole.TraficLigne) []byte {
	r := protocole.TraficResume{Debut: debut.Unix() - debut.Unix()%60, Duree: 60, Exportateur: exportateur, Lignes: lignes}
	brut, _ := json.Marshal(r)
	return brut
}

func lan(ip string, recu, envoye uint64) protocole.TraficLigne {
	return protocole.TraficLigne{Genre: protocole.TraficLAN, Cle: ip, Recu: recu, Envoye: envoye}
}

func internet(ip, local string, recu, envoye uint64) protocole.TraficLigne {
	return protocole.TraficLigne{Genre: protocole.TraficInternet, Cle: ip, Local: local, Recu: recu, Envoye: envoye}
}

func service(s string, recu, envoye uint64) protocole.TraficLigne {
	return protocole.TraficLigne{Genre: protocole.TraficService, Cle: s, Recu: recu, Envoye: envoye}
}

// Réception : token collecteur et exportateur rattaché acceptés ; agent
// normal, exportateur d'un autre collecteur, corps invalide, fenêtre hors
// période refusés ; renvoi d'une fenêtre = remplacement.
func TestReception(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	tokCol, col := b.machine("collecteur-lan", "collecteur")
	_, colB := b.machine("collecteur-bureau", "collecteur")
	tokAgent, _ := b.machine("web1", "agent")
	b.equipement("opnsense", col, "maison")
	b.equipement("fw-bureau", colB, "bureau")
	debut := b.now.Add(-5 * time.Minute)

	// 1. Collecteur, exportateur rattaché : rangé.
	corps := resume(debut, "opnsense", lan("192.168.1.20", 1000, 200), internet("93.184.216.34", "192.168.1.20", 900, 150), service("tcp/443", 950, 180))
	if code, msg := b.envoyer(tokCol, corps); code != http.StatusNoContent {
		t.Fatalf("collecteur : %d %s", code, msg)
	}
	// 2. Agent normal : refusé (403), rien de rangé.
	if code, _ := b.envoyer(tokAgent, resume(debut.Add(-time.Minute), "opnsense", lan("192.168.1.21", 5, 5))); code != http.StatusForbidden {
		t.Errorf("agent normal : %d (403 attendu)", code)
	}
	// 3. Exportateur d'un autre collecteur : 403.
	if code, _ := b.envoyer(tokCol, resume(debut, "fw-bureau", lan("10.0.0.5", 5, 5))); code != http.StatusForbidden {
		t.Errorf("exportateur d'un autre collecteur : %d (403 attendu)", code)
	}
	// Exportateur inconnu, ou le collecteur lui-même : 403.
	for _, nom := range []string{"inconnu", "collecteur-lan", "web1"} {
		if code, _ := b.envoyer(tokCol, resume(debut, nom, lan("10.0.0.5", 5, 5))); code != http.StatusForbidden {
			t.Errorf("exportateur %s : %d (403 attendu)", nom, code)
		}
	}
	// 4. Sans token : 401.
	if code, _ := b.envoyer("", corps); code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", code)
	}
	// 5. Corps invalides : 400 ; trop gros : 413.
	invalides := map[string][]byte{
		"json cassé":          []byte(`{"debut":`),
		"champ inconnu":       []byte(`{"debut":60,"duree":60,"exportateur":"opnsense","lignes":[],"pirate":1}`),
		"début non multiple":  []byte(fmt.Sprintf(`{"debut":%d,"duree":60,"exportateur":"opnsense","lignes":[]}`, debut.Unix()+7)),
		"adresse publique":    resume(debut, "opnsense", lan("8.8.8.8", 1, 1)),
		"zone IPv6 longue":    resume(debut, "opnsense", lan("fd00::1%"+strings.Repeat("z", 60_000), 1, 1)),
		"service invalide":    resume(debut, "opnsense", service("http", 1, 1)),
		"trop vieille (25 h)": resume(b.now.Add(-25*time.Hour), "opnsense", lan("192.168.1.20", 1, 1)),
		"futur (+5 min)":      resume(b.now.Add(5*time.Minute), "opnsense", lan("192.168.1.20", 1, 1)),
		"deux documents":      append(resume(debut, "opnsense"), resume(debut, "opnsense")...),
	}
	for quoi, c := range invalides {
		if code, _ := b.envoyer(tokCol, c); code != http.StatusBadRequest {
			t.Errorf("%s : %d (400 attendu)", quoi, code)
		}
	}
	if code, _ := b.envoyer(tokCol, bytes.Repeat([]byte(" "), protocole.MaxTaillePosteTrafic+10)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("corps trop gros : %d (413 attendu)", code)
	}
	// Futur de moins de 2 min : accepté (horloges un peu décalées).
	if code, _ := b.envoyer(tokCol, resume(b.now.Add(time.Minute), "opnsense", lan("192.168.1.30", 1, 1))); code != http.StatusNoContent {
		t.Errorf("futur de 1 min : %d", code)
	}

	bl, err := b.mag.Lire(ctx, b.now.Add(2*time.Minute), time.Hour, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(bl.LAN) != 2 || bl.LAN[0].Cle != "192.168.1.20" || bl.LAN[0].Recu != 1000 || bl.LAN[0].Envoye != 200 {
		t.Errorf("LAN : %+v", bl.LAN)
	}
	if len(bl.Internet) != 1 || bl.Internet[0].Local != "192.168.1.20" || len(bl.Services) != 1 || bl.Exportateurs != 1 {
		t.Errorf("bilan : %+v", bl)
	}

	// 6. Renvoi de la même fenêtre (réponse perdue) : remplacée, pas additionnée.
	if code, _ := b.envoyer(tokCol, resume(debut, "opnsense", lan("192.168.1.20", 4000, 100))); code != http.StatusNoContent {
		t.Fatal("renvoi refusé")
	}
	bl, _ = b.mag.Lire(ctx, b.now.Add(2*time.Minute), time.Hour, "", 50)
	if len(bl.LAN) != 2 || bl.LAN[0].Recu != 4000 || bl.LAN[0].Envoye != 100 || len(bl.Internet) != 0 || len(bl.Services) != 0 {
		t.Errorf("renvoi : fenêtre pas remplacée : %+v", bl)
	}
	// L'heure suit (vue 24 h, lue par heure).
	bl, _ = b.mag.Lire(ctx, b.now.Add(2*time.Minute), 24*time.Hour, "", 50)
	if len(bl.LAN) != 2 || bl.LAN[0].Recu != 4000 {
		t.Errorf("heure pas refaite après le renvoi : %+v", bl.LAN)
	}
	// Filtre du site (site de l'exportateur).
	if bl, _ = b.mag.Lire(ctx, b.now.Add(2*time.Minute), time.Hour, "bureau", 50); !bl.Vide() {
		t.Errorf("site bureau : %+v", bl)
	}
	if bl, _ = b.mag.Lire(ctx, b.now.Add(2*time.Minute), time.Hour, "maison", 50); bl.Vide() {
		t.Error("site maison vide")
	}
	if b.rec.Recus.Load() != 3 {
		t.Errorf("résumés rangés : %d", b.rec.Recus.Load())
	}
	// Une machine supprimée emporte ses lignes.
	if _, err := b.db.Exec(`DELETE FROM machines WHERE nom = 'opnsense'`); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = b.db.QueryRow(`SELECT (SELECT count(*) FROM trafic_minute) + (SELECT count(*) FROM trafic_heure)`).Scan(&n)
	if n != 0 {
		t.Errorf("%d lignes restées après la suppression de l'exportateur", n)
	}
}

// Heure : somme des minutes, « local » de la minute la plus grosse, au plus
// ParHeure lignes par genre ; vue 7 j lue par heure.
func TestHeures(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	_, col := b.machine("collecteur-lan", "collecteur")
	id := b.equipement("opnsense", col, "")
	h := b.now.Truncate(time.Hour).Add(-2 * time.Hour) // heure entière, finie
	for i := 0; i < 3; i++ {
		var lignes []protocole.TraficLigne
		for j := 0; j < protocole.MaxLignesTraficGenre; j++ {
			lignes = append(lignes, internet(fmt.Sprintf("151.101.0.%d", i*50+j+1), "192.168.1.9", uint64(1000+i*50+j), 1))
		}
		lignes = append(lignes, internet("93.184.216.34", "192.168.1."+strconv.Itoa(10+i), uint64(1_000_000*(i+1)), 0))
		r := &protocole.TraficResume{Debut: h.Add(time.Duration(i) * time.Minute).Unix(), Duree: 60, Exportateur: "opnsense", Lignes: lignes[1:]}
		if err := r.Valider(); err != nil {
			t.Fatal(err)
		}
		if err := b.mag.Enregistrer(ctx, id, r); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM trafic_heure WHERE genre = ?`, GenreInternet).Scan(&n)
	if n != ParHeure {
		t.Errorf("heure : %d lignes Internet (%d attendues)", n, ParHeure)
	}
	bl, err := b.mag.Lire(ctx, b.now, 7*24*time.Hour, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(bl.Internet) != 10 || bl.Internet[0].Cle != "93.184.216.34" || bl.Internet[0].Recu != 6_000_000 || bl.Internet[0].Local != "192.168.1.12" {
		t.Errorf("7 j : %+v", bl.Internet[:2])
	}
	if !bl.Debut.Equal(b.now.Add(-7*24*time.Hour).Truncate(time.Hour)) || !bl.Fin.Equal(b.now) {
		t.Errorf("période lue : %v → %v", bl.Debut, bl.Fin)
	}
}

// Adresses trop longues rangées avant leur refus : retirées des deux tables,
// pour tous les exportateurs et toutes les heures ; les vraies lignes restent.
func TestRetirerAdressesLongues(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	_, col := b.machine("collecteur-lan", "collecteur")
	ids := []int64{b.equipement("opnsense", col, ""), b.equipement("fw-bureau", col, "")}
	h := b.now.Truncate(time.Hour).Add(-10 * time.Hour).Unix()
	const max45 = "0000:0000:0000:0000:0000:ffff:192.168.100.200"
	z := strings.Repeat("z", 5000)
	lignes := []struct {
		genre      int
		cle, local string
	}{
		{GenreLAN, "fd00::1%" + z, ""},
		{GenreLAN, "fd00::1%\x00" + z, ""}, // length() s'arrêterait à l'octet nul
		{GenreInternet, "93.184.216.34", "fd00::1%" + z},
		// Ces trois-là restent.
		{GenreLAN, max45, ""},
		{GenreInternet, "93.184.216.35", max45},
		{GenreService, "tcp/443", ""},
	}
	compter := func(cond string) (n int) {
		t.Helper()
		if err := b.db.QueryRow(`SELECT (SELECT count(*) FROM trafic_minute WHERE ` + cond + `) + (SELECT count(*) FROM trafic_heure WHERE ` + cond + `)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	fenetres := 0
	for _, id := range ids {
		for _, k := range []int64{0, 1, 2, 7} { // heures qui se suivent, puis un trou
			for table, debuts := range map[string][]int64{"trafic_minute": {h + k*3600, h + k*3600 + 3540}, "trafic_heure": {h + k*3600}} {
				for _, d := range debuts {
					fenetres++
					for _, l := range lignes {
						if _, err := b.db.Exec(`INSERT INTO `+table+` VALUES (?, ?, ?, ?, ?, 1, 1)`, id, d, l.genre, l.cle, l.local); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		}
	}
	const longues = `octet_length(cle) > 45 OR octet_length(local) > 45`
	if n := compter(longues); n != 3*fenetres {
		t.Fatalf("%d lignes trop longues rangées (%d attendues)", n, 3*fenetres)
	}
	n, err := b.mag.RetirerAdressesLongues(ctx)
	if err != nil || n != int64(3*fenetres) {
		t.Errorf("%d lignes retirées (%d attendues), erreur %v", n, 3*fenetres, err)
	}
	if n, reste := compter(longues), compter("1"); n != 0 || reste != 3*fenetres {
		t.Errorf("restent %d lignes trop longues (0 attendue), %d lignes en tout (%d attendues)", n, reste, 3*fenetres)
	}
	// Une heure refaite ensuite ne ramène rien de long.
	r := &protocole.TraficResume{Debut: h + 60, Duree: 60, Exportateur: "opnsense", Lignes: []protocole.TraficLigne{lan("192.168.1.20", 5, 5)}}
	if err := b.mag.Enregistrer(ctx, ids[0], r); err != nil {
		t.Fatal(err)
	}
	if n := compter(longues); n != 0 {
		t.Errorf("heure refaite : %d lignes trop longues", n)
	}
	// Second passage : rien à retirer.
	if n, err := b.mag.RetirerAdressesLongues(ctx); n != 0 || err != nil {
		t.Errorf("second passage : %d lignes retirées, erreur %v", n, err)
	}
}

// Mesure (MESURE_TRAFIC=1) : un exportateur plein (26 h de détail à 150
// lignes par minute, 30 j d'heures à 300 lignes), temps d'écriture d'une
// fenêtre et de lecture des trois vues, taille de la base.
func TestMesureTrafic(t *testing.T) {
	if os.Getenv("MESURE_TRAFIC") == "" {
		t.Skip("MESURE_TRAFIC non défini")
	}
	b := nouveauBanc(t)
	ctx := context.Background()
	_, col := b.machine("collecteur-lan", "collecteur")
	id := b.equipement("opnsense", col, "")
	fin := b.now
	t0 := time.Now()
	tx, _ := b.db.Begin()
	insH, _ := tx.Prepare(`INSERT INTO trafic_heure(machine_id, heure, genre, cle, local, recu, envoye) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	for h := fin.Truncate(time.Hour).Add(-GardeHeures); h.Before(fin.Truncate(time.Hour).Add(-26 * time.Hour)); h = h.Add(time.Hour) {
		for g := 0; g < 3; g++ {
			for j := 0; j < ParHeure; j++ {
				_, _ = insH.Exec(id, h.Unix(), g, cleMesure(g, j*7%997), "192.168.1.9", 1000+j, 10+j)
			}
		}
	}
	_ = tx.Commit()
	t.Logf("heures (30 j × 300) : %v", time.Since(t0).Round(time.Millisecond))
	t0 = time.Now()
	var pire time.Duration
	for m := fin.Add(-GardeMinutes).Truncate(time.Minute); m.Before(fin); m = m.Add(time.Minute) {
		r := &protocole.TraficResume{Debut: m.Unix(), Duree: 60, Exportateur: "opnsense"}
		k := int(m.Unix() / 60)
		for g, genre := range []string{protocole.TraficLAN, protocole.TraficInternet, protocole.TraficService} {
			for j := 0; j < protocole.MaxLignesTraficGenre; j++ {
				l := protocole.TraficLigne{Genre: genre, Cle: cleMesure(g, (k+j*13)%997), Recu: uint64(1000 + j), Envoye: uint64(j + 1)}
				if g == 1 {
					l.Local = "192.168.1." + strconv.Itoa(j+1)
				}
				r.Lignes = append(r.Lignes, l)
			}
		}
		x := time.Now()
		if err := b.mag.Enregistrer(ctx, id, r); err != nil {
			t.Fatal(err)
		}
		pire = max(pire, time.Since(x))
	}
	n := int(GardeMinutes / time.Minute)
	t.Logf("détail (26 h × 150) : %v, %v par fenêtre, pire %v", time.Since(t0).Round(time.Millisecond), (time.Since(t0) / time.Duration(n)).Round(time.Microsecond), pire.Round(time.Microsecond))
	for _, d := range []time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		x := time.Now()
		bl, err := b.mag.Lire(ctx, fin, d, "", 200)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("lecture %v : %v (%d + %d + %d lignes)", d, time.Since(x).Round(100*time.Microsecond), len(bl.LAN), len(bl.Internet), len(bl.Services))
	}
	var lm, lh int
	_ = b.db.QueryRow(`SELECT count(*) FROM trafic_minute`).Scan(&lm)
	_ = b.db.QueryRow(`SELECT count(*) FROM trafic_heure`).Scan(&lh)
	var pages, taille int64
	_ = b.db.QueryRow(`PRAGMA page_count`).Scan(&pages)
	_ = b.db.QueryRow(`PRAGMA page_size`).Scan(&taille)
	t.Logf("lignes : %d minutes, %d heures ; base : %d Mo", lm, lh, pages*taille>>20)
}

func cleMesure(genre, j int) string {
	switch genre {
	case 0:
		return "192.168." + strconv.Itoa(j/250) + "." + strconv.Itoa(j%250+1)
	case 1:
		return "151.101." + strconv.Itoa(j/250) + "." + strconv.Itoa(j%250+1)
	}
	return "tcp/" + strconv.Itoa(1000+j)
}

// Message du journal : jamais d'adresse ni de nom d'exportateur venu du réseau.
func TestJournalSansAdresse(t *testing.T) {
	b := nouveauBanc(t)
	var j bytes.Buffer
	b.rec.Journal = slog.New(slog.NewTextHandler(&j, nil))
	tokCol, _ := b.machine("collecteur-lan", "collecteur")
	b.envoyer(tokCol, resume(b.now, "exportateur-secret", lan("192.168.77.77", 1, 1)))
	if strings.Contains(j.String(), "exportateur-secret") || strings.Contains(j.String(), "192.168.77.77") {
		t.Errorf("journal : %s", j.String())
	}
}
