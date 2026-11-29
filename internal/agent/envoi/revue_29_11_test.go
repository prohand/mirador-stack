// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// horlogeTest : heure réglable à la main.
type horlogeTest struct {
	mu sync.Mutex
	t  time.Time
}

func (h *horlogeTest) maintenant() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.t
}

func (h *horlogeTest) avancer(d time.Duration) {
	h.mu.Lock()
	h.t = h.t.Add(d)
	h.mu.Unlock()
}

// journalTampon : journal écrit dans un tampon (pour compter les lignes).
type journalTampon struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (j *journalTampon) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.buf.Write(p)
}

func (j *journalTampon) compter(motif string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return strings.Count(j.buf.String(), motif)
}

func (j *journalTampon) logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(j, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// A1 : un lot plus vieux que l'âge maximal est jeté sans envoi et compté,
// en mémoire comme sur disque, y compris après un redémarrage (heure de
// mise en file gardée comme date du fichier).
func TestRevue2911LotsPerimes(t *testing.T) {
	h := &horlogeTest{t: time.Now()}
	dir := filepath.Join(t.TempDir(), "metriques")
	d, err := OuvrirDebord(dir, 10000, 100)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(200)
	f.maintenant = h.maintenant
	f.LimiterAge(AgeMaxMetriques)
	f.AvecDisque(d)
	for _, c := range []byte("abcd") { // a, b sur disque ; c, d en mémoire
		f.Ajouter(lotDe(c, 100))
	}
	if f.LotsDisque() != 2 {
		t.Fatalf("%d lots sur disque, 2 attendus", f.LotsDisque())
	}
	// Date des fichiers = heure de mise en file.
	st, err := os.Stat(d.chemin(d.fichiers[0].num))
	if err != nil || st.ModTime().Sub(h.maintenant()).Abs() > time.Second {
		t.Fatalf("date du fichier : %v (%v)", st.ModTime(), err)
	}
	h.avancer(12 * time.Hour)
	f.Ajouter(lotDe('e', 100)) // c part sur disque, avec son heure d'origine
	h.avancer(12 * time.Hour)  // a, b, c, d ont 24 h ; e en a 12
	if l := f.Premier(); l == nil || l[0] != 'e' {
		t.Fatalf("premier après 24 h : %q, « e » attendu", l)
	}
	if f.Perimes() != 4 || f.LotsDisque() != 0 {
		t.Fatalf("%d périmés (4 attendus), %d sur disque", f.Perimes(), f.LotsDisque())
	}
	_, _, jetes := f.Etat()
	if jetes != 0 {
		t.Errorf("périmés comptés aussi comme jetés : %d", jetes)
	}

	// Redémarrage : l'âge est relu dans la date du fichier.
	f.Ajouter(lotDe('f', 100))
	f.Ajouter(lotDe('g', 100))
	f.Sauver()
	d2, err := OuvrirDebord(dir, 10000, 100)
	if err != nil {
		t.Fatal(err)
	}
	f2 := NewFile(200)
	f2.maintenant = h.maintenant
	f2.LimiterAge(AgeMaxMetriques)
	f2.AvecDisque(d2)
	h.avancer(AgeMaxMetriques - 11*time.Hour) // e : 23 h 50 + 1 h ; f, g : 12 h 50
	var ordre []byte
	for l := f2.Premier(); l != nil; l = f2.Premier() {
		ordre = append(ordre, l[0])
		f2.Retirer(l)
	}
	if string(ordre) != "fg" || f2.Perimes() != 1 {
		t.Fatalf("après redémarrage : %q, %d périmés", ordre, f2.Perimes())
	}
}

// A1 : sans âge maximal (logs), rien n'est jeté pour son âge.
func TestRevue2911SansAgeMax(t *testing.T) {
	h := &horlogeTest{t: time.Now()}
	f := NewFile(1000)
	f.maintenant = h.maintenant
	f.Ajouter(lotDe('a', 10))
	h.avancer(72 * time.Hour)
	if l := f.Premier(); l == nil || f.Perimes() != 0 {
		t.Fatalf("lot jeté sans âge maximal : %q, %d", l, f.Perimes())
	}
}

// A1 : au début d'une reprise, le lot le plus récent part d'abord (même
// quand l'arriéré est sur disque), puis les anciens dans l'ordre.
func TestRevue2911RepriseRecentDabord(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "metriques")
	d, _ := OuvrirDebord(dir, 10000, 100)
	f := NewFile(200)
	f.AvecDisque(d)
	for _, c := range []byte("abcd") { // a, b sur disque ; c, d en mémoire
		f.Ajouter(lotDe(c, 100))
	}
	srv := &serveurTest{codes: []int{503}}
	annuler, e := lancer(t, srv, f)
	defer annuler()
	attendre(t, func() bool { return e.Envoyes.Load() == 4 })
	srv.mu.Lock()
	defer srv.mu.Unlock()
	var ordre []byte
	for _, r := range srv.recus {
		ordre = append(ordre, r[0])
	}
	// a échoue (503) ; puis d (le plus récent), puis a, b, c.
	if string(ordre) != "dabc" {
		t.Fatalf("ordre de reprise : %q, « dabc » attendu", ordre)
	}
	// Dernier sans rien en mémoire : le plus récent du disque.
	f.Ajouter(lotDe('x', 100))
	f.Ajouter(lotDe('y', 100))
	f.Ajouter(lotDe('z', 100)) // x sur disque
	f.Sauver()                 // y, z sur disque
	if l := f.Dernier(); l == nil || l[0] != 'z' {
		t.Fatalf("dernier depuis le disque : %q", l)
	}
}

// A2 : lot déplacé sur disque pendant son envoi : reçu une seule fois
// (avant, Retirer ne le retrouvait plus en mémoire et il était renvoyé).
// Repris d'un test de la revue du 29/11.
func TestRevue2911PasDeDoublon(t *testing.T) {
	f := NewFile(300)
	d, err := OuvrirDebord(t.TempDir(), 10000, 300)
	if err != nil {
		t.Fatal(err)
	}
	f.AvecDisque(d)
	lot := func(c byte) []byte { return bytes.Repeat([]byte{c}, 100) }
	f.Ajouter(lot('a'))
	f.Ajouter(lot('b'))
	f.Ajouter(lot('c'))
	var mu sync.Mutex
	recus := map[byte]int{}
	premier := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		recus[b[0]]++
		p := premier
		premier = false
		mu.Unlock()
		if p {
			f.Ajouter(lot('d')) // collecte pendant l'envoi : « a » part sur disque
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	e := NewExpediteur(f, Options{URL: srv.URL, PauseRattrapage: time.Millisecond,
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, fin := context.WithCancel(context.Background())
	go e.Tourner(ctx)
	attendre(t, func() bool { return e.Envoyes.Load() >= 4 })
	time.Sleep(50 * time.Millisecond) // un éventuel doublon aurait le temps de partir
	fin()
	if !e.Attendre(time.Second) {
		t.Fatal("Tourner ne s'arrête pas")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range []byte("abcd") {
		if recus[c] != 1 {
			t.Errorf("lot %c reçu %d fois", c, recus[c])
		}
	}
	if f.LotsDisque() != 0 {
		t.Errorf("%d lots restés sur disque", f.LotsDisque())
	}
}

// A2 : Attendre rend la main à la fin de Tourner (ou tout de suite s'il
// n'a jamais tourné).
func TestRevue2911AttendreFinEnvoi(t *testing.T) {
	e := NewExpediteur(NewFile(100), Options{URL: "http://127.0.0.1:1/"})
	if !e.Attendre(time.Millisecond) {
		t.Error("jamais lancé : Attendre doit répondre tout de suite")
	}
	ctx, fin := context.WithCancel(context.Background())
	go e.Tourner(ctx)
	for !e.lance.Load() {
		time.Sleep(time.Millisecond)
	}
	if e.Attendre(20 * time.Millisecond) {
		t.Error("Attendre a répondu avant l'arrêt")
	}
	fin()
	if !e.Attendre(time.Second) {
		t.Error("fin de Tourner non signalée")
	}
}

// A6 : token refusé : rien avant 1 h ; ensuite une erreur claire par heure
// au plus ; une réponse acceptée remet tout à zéro.
func TestRevue2911TokenRefuse(t *testing.T) {
	h := &horlogeTest{t: time.Now()}
	j := &journalTampon{}
	r := &Refus{Journal: j.logger(), Horloge: h.maintenant}
	r.Noter(http.StatusUnauthorized)
	h.avancer(59 * time.Minute)
	r.Noter(http.StatusForbidden)
	r.Noter(http.StatusServiceUnavailable) // panne : ne change rien
	if r.Actif() || j.compter("ré-enrôler") != 0 {
		t.Fatal("token considéré refusé avant 1 h")
	}
	h.avancer(2 * time.Minute)
	r.Noter(http.StatusUnauthorized)
	r.Noter(http.StatusUnauthorized)
	if !r.Actif() || j.compter("ré-enrôler la machine") != 1 {
		t.Fatalf("après 1 h : actif=%v, %d messages", r.Actif(), j.compter("ré-enrôler"))
	}
	h.avancer(30 * time.Minute)
	r.Noter(http.StatusUnauthorized)
	h.avancer(31 * time.Minute)
	r.Noter(http.StatusUnauthorized)
	if n := j.compter("ré-enrôler"); n != 2 {
		t.Fatalf("%d messages en 2 h, 2 attendus", n)
	}
	r.Noter(http.StatusNoContent)
	if r.Actif() {
		t.Error("toujours refusé après une réponse acceptée")
	}
	var rien *Refus // sans suivi (mirador-collector) : sans effet
	rien.Noter(http.StatusUnauthorized)
	if rien.Actif() {
		t.Error("Refus nil actif")
	}
}

// A6 : token refusé depuis plus d'une heure : l'expéditeur arrête d'écrire
// le tampon disque (les lots qui débordent sont jetés et comptés).
func TestRevue2911TokenRefusePasDeDisque(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "metriques")
	d, _ := OuvrirDebord(dir, 10000, 100)
	f := NewFile(100)
	f.AvecDisque(d)
	r := &Refus{Journal: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r.depuis = time.Now().Add(-2 * time.Hour) // refusé depuis 2 h
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	e := NewExpediteur(f, Options{URL: srv.URL, Refus: r, AttenteMin: time.Millisecond,
		Journal: slog.New(slog.NewTextHandler(io.Discard, nil))})
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	go e.Tourner(ctx)
	f.Ajouter(lotDe('a', 100))
	attendre(t, func() bool { return e.Echecs.Load() >= 1 })
	f.Ajouter(lotDe('b', 100)) // « a » déborde : jeté, pas écrit
	f.Ajouter(lotDe('c', 100))
	f.Sauver() // à l'arrêt non plus
	entrees, _ := os.ReadDir(dir)
	if len(entrees) != 0 || f.LotsDisque() != 0 {
		t.Fatalf("%d fichiers écrits alors que le token est refusé", len(entrees))
	}
	if _, _, jetes := f.Etat(); jetes != 2 {
		t.Errorf("%d lots jetés, 2 attendus", jetes)
	}
}

// A7 : écriture du tampon disque impossible : lot jeté, compté, et une
// seule ligne au journal par heure.
func TestRevue2911ErreurDisqueAuJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "metriques")
	d, _ := OuvrirDebord(dir, 10000, 100)
	j := &journalTampon{}
	d.Journal = j.logger()
	if err := os.RemoveAll(dir); err != nil { // dossier disparu : écriture impossible
		t.Fatal(err)
	}
	f := NewFile(100)
	f.AvecDisque(d)
	for _, c := range []byte("abcd") {
		f.Ajouter(lotDe(c, 100))
	}
	if _, _, jetes := f.Etat(); jetes != 3 {
		t.Errorf("%d lots jetés, 3 attendus", jetes)
	}
	if n := j.compter("tampon disque : écriture impossible"); n != 1 {
		t.Errorf("%d lignes au journal, 1 attendue", n)
	}
	if d.erreurs != 3 {
		t.Errorf("%d erreurs comptées", d.erreurs)
	}
}
