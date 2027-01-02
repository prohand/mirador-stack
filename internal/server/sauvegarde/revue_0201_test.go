// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func hmac256(k []byte, s string) []byte {
	h := hmac.New(sha256.New, k)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// signatureS3 : signature attendue par S3 (SigV4), refaite à part comme le
// fait le serveur : chemin décodé, puis encodé UNE fois (tout sauf lettres,
// chiffres, « - _ . ~ » et « / »).
func signatureS3(r *http.Request, secret string) string {
	var chemin strings.Builder
	for _, c := range []byte(r.URL.Path) {
		if regexp.MustCompile(`[A-Za-z0-9/._~-]`).Match([]byte{c}) {
			chemin.WriteByte(c)
		} else {
			chemin.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}
	champ := func(nom string) string {
		_, x, _ := strings.Cut(r.Header.Get("Authorization"), nom+"=")
		x, _, _ = strings.Cut(x, ",")
		return x
	}
	var entetes strings.Builder
	for _, n := range strings.Split(champ("SignedHeaders"), ";") {
		v := r.Header.Get(n)
		switch n {
		case "host":
			v = r.Host
		case "content-length":
			v = r.Header.Get("Content-Length")
		}
		entetes.WriteString(n + ":" + v + "\n")
	}
	demande := r.Method + "\n" + chemin.String() + "\n\n" + entetes.String() + "\n" + champ("SignedHeaders") + "\n" + r.Header.Get("X-Amz-Content-Sha256")
	h := sha256.Sum256([]byte(demande))
	_, portee, _ := strings.Cut(champ("Credential"), "/")
	p := strings.Split(portee, "/") // date/région/s3/aws4_request
	k := []byte("AWS4" + secret)
	for _, x := range p {
		k = hmac256(k, x)
	}
	return hex.EncodeToString(hmac256(k, "AWS4-HMAC-SHA256\n"+r.Header.Get("X-Amz-Date")+"\n"+portee+"\n"+hex.EncodeToString(h[:])))
}

// Préfixe avec un espace, un accent ou un « + » : le chemin était encodé deux
// fois dans la signature, S3 refusait chaque copie (403).
func TestSignatureS3PrefixeSpecial(t *testing.T) {
	for _, prefixe := range []string{"mirador/", "mes sauvegardes/", "été/", "a+b=c:d@e&f$/", "100%/"} {
		for _, methode := range []string{"envoi", "relecture"} {
			var chemin string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if r.ContentLength > 0 {
					r.Header.Set("Content-Length", "7")
				}
				chemin = r.URL.Path
				if _, s, _ := strings.Cut(r.Header.Get("Authorization"), "Signature="); s != signatureS3(r, "secret-essai") {
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			r, err := PreparerSecrets(Reglages{S3: &S3{Region: "fr", Seau: "seau", Prefixe: prefixe, CleAcces: "A", Secret: "secret-essai"}}, Reglages{}, cle)
			if err != nil {
				t.Fatal(err)
			}
			d := &destinationS3{r: *r.S3, cle: cle}
			d.r.Adresse = srv.URL
			const nom = "mirador-20270102-024300.sauvegarde"
			if methode == "envoi" {
				f := filepath.Join(t.TempDir(), nom)
				if err := os.WriteFile(f, []byte("archive"), 0o600); err != nil {
					t.Fatal(err)
				}
				err = d.Envoyer(ctx, f, 1)
			} else {
				var x io.ReadCloser
				if x, _, err = d.Ouvrir(ctx, nom); err == nil {
					_ = x.Close()
				}
			}
			srv.Close()
			if err != nil || chemin != "/seau/"+prefixe+nom {
				t.Errorf("%s, préfixe %q : %v (chemin %q)", methode, prefixe, err, chemin)
			}
		}
	}
}

// Le jour du passage à l'heure d'été, l'heure décalée du jour était reprise
// pour le lendemain.
func TestProchaineApresHeureEte(t *testing.T) {
	r := ReglagesDefaut()
	r.Heure, r.Fuseau = "02:43", "Europe/Paris"
	l := r.Lieu()
	for _, x := range []struct{ depuis, voulue time.Time }{
		{time.Date(2027, 3, 28, 12, 0, 0, 0, l), time.Date(2027, 3, 29, 2, 43, 0, 0, l)},
		{time.Date(2027, 3, 27, 12, 0, 0, 0, l), time.Date(2027, 3, 28, 3, 43, 0, 0, l)}, // 02:43 n'existe pas ce jour-là
		{time.Date(2027, 10, 30, 12, 0, 0, 0, l), time.Date(2027, 10, 31, 2, 43, 0, 0, l)},
		{time.Date(2027, 12, 31, 23, 59, 0, 0, l), time.Date(2028, 1, 1, 2, 43, 0, 0, l)},
	} {
		if p := r.Prochaine(x.depuis); !p.Equal(x.voulue) {
			t.Errorf("depuis %v : %v, voulue %v", x.depuis, p, x.voulue)
		}
	}
}

func TestTronquerAccents(t *testing.T) {
	for n := range 8 {
		if s := tronquer("été à", n); !utf8.ValidString(s) || len(s) > n {
			t.Errorf("%d octets : %q", n, s)
		}
	}
	if s := tronquer("été", 5); s != "été" {
		t.Errorf("texte entier : %q", s)
	}
}

// Envoi SFTP coupé par l'arrêt du serveur : la copie provisoire reste sur le
// NAS (la connexion est fermée). Elle part à l'envoi suivant.
func TestEnvoiSFTPCoupe(t *testing.T) {
	pemCle, pub := cleClientSSH(t)
	adresse, empreinte := serveurSFTP(t, pub)
	distant, local := t.TempDir(), t.TempDir()
	r, err := PreparerSecrets(Reglages{SFTP: &SFTP{Hote: adresse, Utilisateur: "mirador", Dossier: distant,
		EmpreinteHote: empreinte, CleSSH: pemCle}}, Reglages{}, cle)
	if err != nil {
		t.Fatal(err)
	}
	d := &destinationSFTP{r: *r.SFTP, cle: cle}
	grosse := filepath.Join(local, "mirador-20270102-024300.sauvegarde")
	if err := os.WriteFile(grosse, bytes.Repeat([]byte("x"), 64<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	reste := filepath.Join(distant, filepath.Base(grosse)+".tmp")
	ctxC, couper := context.WithCancel(ctx)
	go func() { // coupé dès que la copie a commencé
		for ctxC.Err() == nil {
			if i, err := os.Stat(reste); err == nil && i.Size() > 0 {
				couper()
			}
			time.Sleep(time.Millisecond)
		}
	}()
	err = d.Envoyer(ctxC, grosse, 5)
	couper()
	if err == nil {
		t.Skip("envoi fini avant la coupure")
	}
	if _, err := os.Stat(reste); err != nil {
		t.Fatalf("la coupure ne laisse plus de copie provisoire : %v", err)
	}
	// Ni les fichiers des autres, ni une copie récente (peut-être en cours).
	for _, n := range []string{"mirador-20270103-010000.sauvegarde.tmp", "photos.tmp", "mirador-20270101-024300.sauvegarde.tmp.garde"} {
		if err := os.WriteFile(filepath.Join(distant, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	suivante := filepath.Join(local, "mirador-20270103-024300.sauvegarde")
	if err := os.WriteFile(suivante, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Envoyer(ctx, suivante, 5); err != nil {
		t.Fatal(err)
	}
	var noms []string
	l, _ := os.ReadDir(distant)
	for _, e := range l {
		noms = append(noms, e.Name())
	}
	if g, voulu := strings.Join(noms, " "), "mirador-20270101-024300.sauvegarde.tmp.garde mirador-20270103-010000.sauvegarde.tmp mirador-20270103-024300.sauvegarde photos.tmp"; g != voulu {
		t.Errorf("sur le NAS : %s", g)
	}
}

// Restauration arrêtée en route : son dossier caché faisait refuser l'essai
// suivant (« pas vide »). Une restauration encore en cours n'est pas touchée.
func TestRestaurationCoupee(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	e := lancer(t, planificateurTest(t, src, &maintenant), 1)
	brut, err := os.ReadFile(e.Fichier)
	if err != nil {
		t.Fatal(err)
	}
	dossier := t.TempDir()
	reste := filepath.Join(dossier, prefixeRestauration+"123")
	if err := os.MkdirAll(filepath.Join(reste, "base"), 0o700); err != nil {
		t.Fatal(err)
	}
	verrou, libre, err := verrouiller(reste)
	if err != nil || !libre {
		t.Fatal(libre, err)
	}
	if _, err := Restaurer(bytes.NewReader(brut), cle, dossier, TailleMaxRestauration); err == nil {
		t.Error("deux restaurations en même temps")
	}
	if _, err := os.Stat(filepath.Join(reste, "base")); err != nil {
		t.Error("restauration en cours effacée")
	}
	_ = verrou.Close() // programme arrêté
	if _, err := Restaurer(bytes.NewReader(brut), cle, dossier, TailleMaxRestauration); err != nil {
		t.Fatalf("après une coupure : %v", err)
	}
	if l, _ := filepath.Glob(filepath.Join(dossier, ".*")); len(l) != 0 {
		t.Errorf("restes : %v", l)
	}
	if _, err := os.Stat(filepath.Join(dossier, "mirador.db")); err != nil {
		t.Error(err)
	}
	// Des données en place : toujours refusé.
	if _, err := Restaurer(bytes.NewReader(brut), cle, dossier, TailleMaxRestauration); err == nil {
		t.Error("données existantes remplacées")
	}
}
