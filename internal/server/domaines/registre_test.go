// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	essais "mirador-stack/internal/sondes"
)

func lireReponse(t *testing.T, s string) Registre {
	t.Helper()
	var x reponseRDAP
	if err := json.Unmarshal([]byte(s), &x); err != nil {
		t.Fatal(err)
	}
	return x.registre()
}

func TestRegistre(t *testing.T) {
	const ovh = `{"status":["Client Transfer Prohibited","active"],"events":[{"eventAction":"registration","eventDate":"2010-01-02T00:00:00Z"}],"entities":[
		{"roles":["registrant"],"vcardArray":["vcard",[["fn",{},"text","Une Personne"]]]},
		{"roles":["sponsor","registrar"],"publicIds":[{"type":"IANA Registrar ID","identifier":"433"}],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text"," OVH  sas "]]]}]}`
	r := lireReponse(t, ovh)
	if r.Bureau != "OVH sas" || r.BureauID != "433" || r.Cree != time.Date(2010, 1, 2, 0, 0, 0, 0, time.UTC).Unix() || !r.Verrouille() || r.Transfert() || r.Suspendu() {
		t.Fatalf("%+v", r)
	}
	if x := lireReponse(t, `{"status":["clientTransferProhibited"]}`); !x.Verrouille() {
		t.Error("état écrit en un mot : pas reconnu")
	}
	// Écrits de travers : rien, mais pas d'erreur (la date reste lue).
	if x := lireReponse(t, `{"status":"active","entities":[{"roles":"registrar"},3,{"roles":["registrar"],"vcardArray":["vcard"]}]}`); x.Bureau != "" || x.Etats != nil {
		t.Errorf("réponse de travers : %+v", x)
	}
	for nom, voulu := range map[string]bool{"example.org": true, "example.fr": false, "example.xn--p1ai": false} {
		if (Domaine{Nom: nom, Registre: Registre{Etats: []string{"active"}}}).SansVerrou() != voulu {
			t.Errorf("%s : %v attendu", nom, voulu)
		}
	}
	if (Domaine{Nom: "example.org"}).SansVerrou() {
		t.Error("états inconnus : ne rien dire")
	}
}

func TestRegistreChange(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	quoi := func(r Registre) (l []string) {
		for _, c := range r.Recents() {
			l = append(l, c.Quoi)
		}
		return l
	}
	a := Registre{Bureau: "OVH", BureauID: "433", Etats: []string{"client transfer prohibited"}}
	if r := a.comparer(Registre{}, false, t0); len(r.Changements) != 0 {
		t.Errorf("première lecture : %v", r.Changements)
	}
	// Même numéro, ou nom écrit autrement : même bureau.
	if r := (Registre{Bureau: "OVH SAS", BureauID: "433", Etats: a.Etats}).comparer(a, true, t0); len(r.Changements) != 0 {
		t.Errorf("même numéro : %v", r.Changements)
	}
	// Réponse qui ne dit plus rien : ce n'est pas un changement.
	if r := (Registre{}).comparer(a, true, t0); len(r.Changements) != 0 || r.Bureau != "OVH" || !r.Verrouille() {
		t.Errorf("réponse vide : %+v", r)
	}
	vole := Registre{Bureau: "Autre", BureauID: "9", Etats: []string{"pending transfer"}}.comparer(a, true, t0)
	if l := quoi(vole); !slices.Equal(l, []string{QuoiTransfert, QuoiVerrou, QuoiBureau}) {
		t.Errorf("vol : %v", l)
	}
	if r := vole.comparer(vole, true, t0.Add(time.Hour)); len(r.Changements) != 3 {
		t.Errorf("rien de neuf : %v", r.Changements)
	}
	// Revenu comme avant : gardé dans l'historique, plus à traiter.
	if r := a.comparer(vole, true, t0.Add(time.Hour)); len(quoi(r)) != 0 || len(r.Changements) != 4 {
		t.Errorf("revenu : %v, %d changements", quoi(r), len(r.Changements))
	}
	if r := vole.comparer(vole, true, t0.Add(31*24*time.Hour)); len(r.Changements) != 0 {
		t.Errorf("après 30 jours : %v", r.Changements)
	}
}

// Base : lu, gardé pendant une panne, relu à la demande dix minutes après au
// plus tôt ; une ligne d'avant la mise à jour est complétée sans attendre.
func TestRegistreEnBase(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	n, panne := 0, false
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dns.json" {
			_, _ = w.Write([]byte(`{"services":[[["org"],["` + srv.URL + `/"]]]}`))
			return
		}
		if n++; panne {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"events":[{"eventAction":"expiration","eventDate":"2028-01-01T00:00:00Z"}],"status":["client transfer prohibited"],"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text","OVH"]]]}]}`))
	}))
	defer srv.Close()
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	maintenant := t0
	s := &Suivi{DB: db, Client: srv.Client(), Annuaire: srv.URL + "/dns.json", Maintenant: func() time.Time { return maintenant },
		Sondes: func(context.Context) ([]essais.Sonde, error) {
			return []essais.Sonde{{Type: essais.HTTP, Cible: "https://www.example.org/"}}, nil
		}}
	if _, err := db.Exec(`INSERT INTO domaines(nom, sous, expire, verifie_le) VALUES ('example.org', 'www', 1, ?)`, t0.Unix()); err != nil {
		t.Fatal(err)
	}
	tour := func(tout bool, voulu int) Domaine {
		t.Helper()
		if err := s.tour(ctx, tout); err != nil {
			t.Fatal(err)
		}
		if n != voulu {
			t.Errorf("%d demandes, %d voulues", n, voulu)
		}
		l, err := Lister(ctx, db)
		if err != nil || len(l) != 1 {
			t.Fatal(l, err)
		}
		return l[0]
	}
	if d := tour(false, 1); d.Registre.Bureau != "OVH" || !d.Registre.Verrouille() || d.Expire.Year() != 2028 {
		t.Errorf("%+v", d)
	}
	tour(false, 1)
	maintenant = t0.Add(5 * time.Minute)
	tour(true, 1)
	maintenant, panne = t0.Add(11*time.Minute), true
	if d := tour(true, 2); d.Registre.Bureau != "OVH" || d.Erreur == "" || len(d.Registre.Changements) != 0 {
		t.Errorf("panne : %+v", d)
	}
}

func TestNotes(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	ecrire := func(n Note) int {
		t.Helper()
		tx, err := db.Begin()
		if err == nil {
			err = EcrireNote(ctx, tx, n, time.Unix(5, 0))
		}
		if err == nil {
			err = tx.Commit()
		}
		m, err2 := ListerNotes(ctx, db)
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		return len(m)
	}
	n := Note{Nom: "example.org", Prix: 1250, Renouvellement: RenouvelleAuto, Par: "admin"}
	if ecrire(n) != 1 || ecrire(n) != 1 || ecrire(Note{Nom: "example.org"}) != 0 {
		t.Error("note : écrite, réécrite, puis effacée")
	}
	if (Note{Renouvellement: "x"}).Valider() == nil || (Note{Prix: -1}).Valider() == nil || n.Valider() != nil {
		t.Error("bornes")
	}
}
