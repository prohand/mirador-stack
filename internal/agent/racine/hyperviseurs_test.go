// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// dossiersHV : remplace les chemins de l'assistant par un dossier de test.
func dossiersHV(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	a1, a2, a3, a4, a5 := dossierLibvirt, dossierLibvirtRun, dossierLibvirtInstan, dossierMachines, socketsIncus
	t.Cleanup(func() {
		dossierLibvirt, dossierLibvirtRun, dossierLibvirtInstan, dossierMachines, socketsIncus = a1, a2, a3, a4, a5
	})
	dossierLibvirt = filepath.Join(d, "etc/libvirt/qemu")
	dossierLibvirtRun = filepath.Join(d, "run/libvirt/qemu")
	dossierLibvirtInstan = filepath.Join(d, "var/lib/libvirt/qemu/snapshot")
	dossierMachines = filepath.Join(d, "var/lib/machines")
	socketsIncus = nil
	return d
}

func ecrireHV(t *testing.T, chemin, contenu string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(chemin), 0o755)
	if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLireLibvirtEtNspawn(t *testing.T) {
	dossiersHV(t)
	// Rien d'installé : rien, sans erreur.
	if l, errs := lireHyperviseurs(context.Background()); l != nil || errs != nil {
		t.Fatalf("sans hyperviseur : %+v %v", l, errs)
	}

	domaine := func(nom, memoire, unite, vcpu, os string) string {
		return `<domain type='kvm'><name>` + nom + `</name><uuid>1b4e28ba-2fa1-11d2-883f-0016d3cca427</uuid>` +
			`<metadata><libosinfo:libosinfo xmlns:libosinfo="http://libosinfo.org/xmlns/libvirt/domain/1.0">` +
			`<libosinfo:os id="` + os + `"/></libosinfo:libosinfo></metadata>` +
			`<memory unit='` + unite + `'>` + memoire + `</memory><vcpu placement='static'>` + vcpu + `</vcpu>` +
			`<devices><graphics type='vnc' passwd='secret'/></devices></domain>`
	}
	ecrireHV(t, filepath.Join(dossierLibvirt, "web-01.xml"), domaine("web-01", "4194304", "KiB", "2", "http://debian.org/debian/12"))
	ecrireHV(t, filepath.Join(dossierLibvirt, "win11.xml"), domaine("win11", "8", "GiB", "4", "http://microsoft.com/win/11"))
	// Nom refusé (balise), fichier qui n'est pas du XML, réseau (dossier) : ignorés.
	ecrireHV(t, filepath.Join(dossierLibvirt, "piege.xml"), domaine("&lt;script&gt;", "1", "GiB", "1", ""))
	ecrireHV(t, filepath.Join(dossierLibvirt, "casse.xml"), "pas du xml")
	ecrireHV(t, filepath.Join(dossierLibvirt, "networks/default.xml"), "<network/>")
	// Lien vers un autre fichier : jamais suivi.
	if err := os.Symlink("/etc/passwd", filepath.Join(dossierLibvirt, "lien.xml")); err != nil {
		t.Fatal(err)
	}
	// En marche : web-01, et une VM transitoire (sans définition).
	ecrireHV(t, filepath.Join(dossierLibvirtRun, "web-01.xml"), domaine("web-01", "4194304", "KiB", "2", ""))
	ecrireHV(t, filepath.Join(dossierLibvirtRun, "essai.xml"), domaine("essai", "1024", "MiB", "1", ""))
	ecrireHV(t, filepath.Join(dossierLibvirtRun, "essai.pid"), "1234")
	// Instantanés de web-01 : deux, le plus ancien le 01/11/2026.
	ecrireHV(t, filepath.Join(dossierLibvirtInstan, "web-01/avant-maj.xml"),
		"<domainsnapshot><name>avant-maj</name><state>running</state><creationTime>1793534400</creationTime><domain/></domainsnapshot>")
	ecrireHV(t, filepath.Join(dossierLibvirtInstan, "web-01/hier.xml"),
		"<domainsnapshot><name>hier</name><creationTime>1795000000</creationTime></domainsnapshot>")
	// nspawn : un dossier, une image .raw, un verrou et un fichier ignorés.
	_ = os.MkdirAll(filepath.Join(dossierMachines, "debian-12"), 0o700)
	ecrireHV(t, filepath.Join(dossierMachines, "arch.raw"), "")
	ecrireHV(t, filepath.Join(dossierMachines, ".#arch.rawabc"), "")
	ecrireHV(t, filepath.Join(dossierMachines, "notes.txt"), "")

	l, errs := lireHyperviseurs(context.Background())
	if len(errs) != 0 {
		t.Fatalf("erreurs : %v", errs)
	}
	par := map[string]InviteHV{}
	for _, inv := range l {
		par[inv.Plateforme+"/"+inv.Nom] = inv
	}
	if len(l) != 5 {
		t.Fatalf("invités : %+v", l)
	}
	web := par["libvirt/web-01"]
	if !web.EnMarche || web.Coeurs != 2 || web.MemoireMax != 4<<30 || web.Systeme != "debian 12" || web.Type != "vm" {
		t.Errorf("web-01 : %+v", web)
	}
	if web.Instantanes != 2 || !web.PlusAncien.Equal(time.Unix(1793534400, 0)) {
		t.Errorf("instantanés de web-01 : %d, %v", web.Instantanes, web.PlusAncien)
	}
	if w := par["libvirt/win11"]; w.EnMarche || w.MemoireMax != 8<<30 || w.Coeurs != 4 || w.Systeme != "win 11" || w.Instantanes != 0 {
		t.Errorf("win11 : %+v", w)
	}
	if e := par["libvirt/essai"]; !e.EnMarche || e.MemoireMax != 1<<30 {
		t.Errorf("VM transitoire : %+v", e)
	}
	// Mot de passe VNC du XML : jamais gardé.
	if strings.Contains(sprintf("%+v", l), "secret") {
		t.Error("mot de passe VNC gardé")
	}
	if _, ok := par["nspawn/debian-12"]; !ok {
		t.Error("nspawn : dossier absent")
	}
	if a, ok := par["nspawn/arch"]; !ok || a.Type != "ct" {
		t.Error("nspawn : image .raw absente")
	}
}

func TestUnitesHV(t *testing.T) {
	for _, c := range []struct {
		v, u string
		n    int64
	}{{"2097152", "", 2 << 30}, {"2097152", "KiB", 2 << 30}, {"2", "G", 2 << 30}, {"1000", "MB", 1e9}, {"-1", "KiB", 0}, {"1", "parsec", 0}} {
		if g := octetsLibvirt(c.v, c.u); g != c.n {
			t.Errorf("octetsLibvirt(%q, %q) = %d", c.v, c.u, g)
		}
	}
	for s, n := range map[string]int64{"2GiB": 2 << 30, "512MB": 512e6, "1073741824": 1 << 30, "50%": 0, "": 0, "9999999999PiB": 0} {
		if g := octetsIncus(s); g != n {
			t.Errorf("octetsIncus(%q) = %d", s, g)
		}
	}
	for s, n := range map[string]float64{"2": 2, "0-3": 4, "0-1,6": 3, "": 0, "a": 0, "3-1": 0, "0-99999": 0} {
		if g := coeursIncus(s); g != n {
			t.Errorf("coeursIncus(%q) = %v", s, g)
		}
	}
	if systemeLibosinfo("http://fedoraproject.org/fedora/40") != "fedora 40" || systemeLibosinfo("") != "" {
		t.Error("systemeLibosinfo")
	}
}

// fauxIncus : API Incus sur un socket Unix ; repond donne la réponse.
func fauxIncus(t *testing.T, repond func(w http.ResponseWriter, r *http.Request)) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "unix.socket")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(repond), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return socket
}

const reponseIncus = `{"type":"sync","status":"Success","status_code":200,"metadata":[
 {"name":"web","project":"default","type":"container","status":"Running",
  "config":{"environment.SECRET":"ne-pas-lire"},
  "expanded_config":{"limits.cpu":"2","limits.memory":"1GiB","image.os":"Debian","image.release":"bookworm","environment.SECRET":"ne-pas-lire"},
  "state":{"status":"Running","memory":{"usage":123456},"cpu":{"usage":999}},
  "snapshots":[{"name":"snap0","created_at":"2026-11-01T10:00:00Z"},{"name":"snap1","created_at":"2026-12-10T10:00:00Z"}]},
 {"name":"win","project":"labo","type":"virtual-machine","status":"Running",
  "expanded_config":{"limits.cpu":"0-3","limits.memory":"50%"},
  "state":{"status":"Running","memory":{"usage":2147483648}},"snapshots":null},
 {"name":"arret","project":"default","type":"container","status":"Stopped","expanded_config":{},"state":null},
 {"name":"../piege","project":"default","type":"container","status":"Running"}
]}`

func TestLireIncus(t *testing.T) {
	var methodes, chemins []string
	socket := fauxIncus(t, func(w http.ResponseWriter, r *http.Request) {
		methodes = append(methodes, r.Method)
		chemins = append(chemins, r.URL.RequestURI())
		_, _ = w.Write([]byte(reponseIncus))
	})
	l, err := lireIncus(context.Background(), socket, "incus")
	if err != nil {
		t.Fatal(err)
	}
	if len(methodes) != 1 || methodes[0] != http.MethodGet || chemins[0] != "/1.0/instances?recursion=2&all-projects=true" {
		t.Errorf("requêtes : %v %v", methodes, chemins)
	}
	if len(l) != 3 {
		t.Fatalf("instances : %+v", l)
	}
	// Tri : projet « default » (vide) d'abord.
	arret, web, win := l[0], l[1], l[2]
	if web.Nom != "web" || !web.EnMarche || web.Type != "ct" || web.Coeurs != 2 || web.MemoireMax != 1<<30 ||
		web.Systeme != "Debian bookworm" || web.Instantanes != 2 || web.PlusAncien.Format("2006-01-02") != "2026-11-01" || web.Memoire != 0 {
		t.Errorf("web : %+v", web)
	}
	if win.Projet != "labo" || win.Type != "vm" || win.Coeurs != 4 || win.MemoireMax != 0 || win.Memoire != 2<<30 {
		t.Errorf("win : %+v", win)
	}
	if arret.Nom != "arret" || arret.EnMarche {
		t.Errorf("arret : %+v", arret)
	}
	// Aucune variable d'environnement gardée (le type n'a pas de champ pour).
	if strings.Contains(strings.ToLower(sprintf("%+v", l)), "ne-pas-lire") {
		t.Error("secret gardé")
	}
}

func TestLireIncusAncienEtErreurs(t *testing.T) {
	// Ancienne version : « all-projects » refusé → projet par défaut.
	var chemins []string
	socket := fauxIncus(t, func(w http.ResponseWriter, r *http.Request) {
		chemins = append(chemins, r.URL.RequestURI())
		if r.URL.Query().Has("all-projects") {
			http.Error(w, `{"type":"error","error":"inconnu"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"type":"sync","metadata":[{"name":"a","type":"container","status":"Running"}]}`))
	})
	l, err := lireIncus(context.Background(), socket, "lxd")
	if err != nil || len(l) != 1 || l[0].Plateforme != "lxd" || len(chemins) != 2 {
		t.Fatalf("ancienne version : %+v %v %v", l, err, chemins)
	}

	// Réponse trop grosse : refusée, rien de gardé.
	gros := fauxIncus(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"type":"sync","metadata":[{"name":"` + strings.Repeat("a", tailleMaxAPIIncus+10) + `"}]}`))
	})
	if l, err := lireIncus(context.Background(), gros, "incus"); err == nil || l != nil {
		t.Errorf("réponse trop grosse acceptée : %d, %v", len(l), err)
	}

	// Réponse asynchrone ou redirection : refusée.
	redir := fauxIncus(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://exemple.invalid/", http.StatusFound)
	})
	if _, err := lireIncus(context.Background(), redir, "incus"); err == nil {
		t.Error("redirection suivie")
	}

	// Socket présent mais démon arrêté : erreur notée, le reste continue.
	dossiersHV(t)
	socketsIncus = []struct{ Plateforme, Chemin string }{{"incus", filepath.Join(t.TempDir(), "absent.socket")}}
	ecrireHV(t, socketsIncus[0].Chemin, "") // fichier ordinaire : la connexion échoue
	_ = os.MkdirAll(filepath.Join(dossierMachines, "c1"), 0o700)
	l, errs := lireHyperviseurs(context.Background())
	if len(errs) != 1 || !strings.HasPrefix(errs[0].Error(), "incus : ") || len(l) != 1 {
		t.Errorf("démon arrêté : %+v %v", l, errs)
	}
}

// BenchmarkLireHyperviseurs : 100 VM libvirt (3 instantanés chacune) et
// 100 instances Incus, comme un passage de l'assistant (SPEC § 214.10).
func BenchmarkLireHyperviseurs(b *testing.B) {
	t := &testing.T{}
	dossiersHV(t)
	xmlVM := strings.Repeat("<disk type='file'><source file='/var/lib/libvirt/images/x.qcow2'/></disk>", 60) // ~5 Kio, comme un vrai
	for i := range 100 {
		n := sprintf("vm%03d", i)
		ecrireHV(t, filepath.Join(dossierLibvirt, n+".xml"), `<domain type='kvm'><name>`+n+`</name><memory unit='KiB'>4194304</memory><vcpu>2</vcpu><devices>`+xmlVM+`</devices></domain>`)
		for j := range 3 {
			ecrireHV(t, filepath.Join(dossierLibvirtInstan, n, sprintf("s%d.xml", j)), `<domainsnapshot><name>s</name><creationTime>1795000000</creationTime><domain>`+xmlVM+`</domain></domainsnapshot>`)
		}
	}
	var corps strings.Builder
	corps.WriteString(`{"type":"sync","metadata":[`)
	for i := range 100 {
		if i > 0 {
			corps.WriteString(",")
		}
		corps.WriteString(sprintf(`{"name":"c%d","project":"default","type":"container","status":"Running","expanded_config":{"limits.cpu":"2","limits.memory":"1GiB","image.os":"Debian","image.release":"bookworm","volatile.eth0.hwaddr":"00:16:3e:00:00:01"},"state":{"memory":{"usage":1234},"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.%d"}],"counters":{"bytes_received":1}}}},"snapshots":[{"name":"s","created_at":"2026-12-01T00:00:00Z"}]}`, i, i))
	}
	corps.WriteString(`]}`)
	reponse := corps.String()
	socket := fauxIncus(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(reponse)) })
	socketsIncus = []struct{ Plateforme, Chemin string }{{"incus", socket}}
	b.ReportAllocs()
	for b.Loop() {
		l, errs := lireHyperviseurs(context.Background())
		if len(l) != 200 || len(errs) != 0 {
			b.Fatalf("%d invités, %v", len(l), errs)
		}
	}
}
