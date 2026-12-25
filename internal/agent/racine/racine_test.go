// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
)

// progFactices : sorties d'exemple des programmes (aucun n'est lancé).
type progFactices struct {
	ipt, ipt6, nft, scan    []byte
	errIpt, errIpt6, errNft error
	appelsNft               int
	disques                 map[string][]byte
	appelsSmart             int
}

func (p *progFactices) iptablesInput() ([]byte, error) { return p.ipt, p.errIpt }
func (p *progFactices) ip6tablesInput() ([]byte, error) {
	if p.ipt6 == nil && p.errIpt6 == nil {
		return nil, errAbsent // cas d'avant le § 229 : pas d'ip6tables
	}
	return p.ipt6, p.errIpt6
}
func (p *progFactices) nftRuleset() ([]byte, error) { p.appelsNft++; return p.nft, p.errNft }
func (p *progFactices) smartScan() ([]byte, error)  { return p.scan, nil }
func (p *progFactices) smartDisque(d, _ string) ([]byte, error) {
	p.appelsSmart++
	return p.disques[d], nil
}

const iptablesDrop = `-P INPUT DROP
-A INPUT -i lo -j ACCEPT
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -p tcp -m tcp --dport 22 -j ACCEPT
`

const iptablesAccept = "-P INPUT ACCEPT\n"

const nftDrop = `table inet filter {
	chain input {
		type filter hook input priority filter; policy drop;
		ct state established,related accept
		iif "lo" accept
		tcp dport 22 accept
	}
	chain forward {
		type filter hook forward priority filter; policy drop;
	}
}
`

func TestPareFeu(t *testing.T) {
	cas := []struct {
		nom       string
		prog      *progFactices
		outil     string
		politique string
		regles    int
	}{
		{"iptables DROP", &progFactices{ipt: []byte(iptablesDrop)}, "iptables", "DROP", 3},
		{"iptables ACCEPT puis nftables drop", &progFactices{ipt: []byte(iptablesAccept), nft: []byte(nftDrop)}, "nftables", "DROP", 3},
		{"iptables ACCEPT, pas de nft", &progFactices{ipt: []byte(iptablesAccept), errNft: errAbsent}, "iptables", "ACCEPT", 0},
		{"aucun outil", &progFactices{errIpt: errAbsent, errNft: errAbsent}, "aucun", "AUCUNE", 0},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			pf, err := lirePareFeu(c.prog)
			if err != nil {
				t.Fatal(err)
			}
			if pf.Outil != c.outil || pf.Politique != c.politique || pf.Regles != c.regles {
				t.Errorf("obtenu %+v", pf)
			}
		})
	}
}

const scanSmart = `{"devices":[
 {"name":"/dev/sda","type":"sat"},
 {"name":"/dev/nvme0","type":"nvme"},
 {"name":"/dev/sdb","type":"sat"},
 {"name":"/dev/sdz; rm -rf /","type":"sat"},
 {"name":"/dev/sdc","type":"sat -d autre"}
]}`

const smartATA = `{"model_name":"WDC WD40EFRX","smart_status":{"passed":true},
 "temperature":{"current":38},"power_on_time":{"hours":41000},
 "ata_smart_attributes":{"table":[
  {"id":5,"name":"Reallocated_Sector_Ct","raw":{"value":8}},
  {"id":9,"name":"Power_On_Hours","raw":{"value":41000}},
  {"id":197,"name":"Current_Pending_Sector","raw":{"value":0}}]}}`

const smartNVMe = `{"model_name":"Samsung SSD 980","smart_status":{"passed":false},
 "temperature":{"current":51},"power_on_time":{"hours":1200},
 "nvme_smart_health_information_log":{"available_spare":97}}`

const smartVeille = `{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)","severity":"information"}]}}`

func TestSmart(t *testing.T) {
	prog := &progFactices{scan: []byte(scanSmart), disques: map[string][]byte{
		"/dev/sda": []byte(smartATA), "/dev/nvme0": []byte(smartNVMe), "/dev/sdb": []byte(smartVeille),
	}}
	disques, err := lireSmart(prog)
	if err != nil {
		t.Fatal(err)
	}
	if prog.appelsSmart != 3 {
		t.Errorf("les noms ou types suspects doivent être ignorés (%d appels)", prog.appelsSmart)
	}
	if len(disques) != 3 {
		t.Fatalf("3 disques attendus : %+v", disques)
	}
	sda, nvme, sdb := disques[0], disques[1], disques[2]
	if sda.Nom != "sda" || !*sda.SanteOK || *sda.Temperature != 38 || sda.Attributs["Reallocated_Sector_Ct"] != 8 {
		t.Errorf("sda mal lu : %+v", sda)
	}
	if _, garde := sda.Attributs["Power_On_Hours"]; garde {
		t.Error("seuls les attributs utiles sont gardés")
	}
	if *nvme.SanteOK || *nvme.ReserveNVMe != 97 {
		t.Errorf("nvme mal lu : %+v", nvme)
	}
	if !sdb.EnVeille || sdb.SanteOK != nil {
		t.Errorf("disque en veille mal lu : %+v", sdb)
	}
}

// ecrireCertificat crée un certificat autosigné dans dir/nom.
func ecrireCertificat(t testing.TB, chemin, cn string, fin time.Time) {
	t.Helper()
	cle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	modele := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		Issuer:       pkix.Name{CommonName: cn},
		NotBefore:    fin.Add(-90 * 24 * time.Hour),
		NotAfter:     fin,
	}
	der, err := x509.CreateCertificate(rand.Reader, modele, modele, &cle.PublicKey, cle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chemin, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCertificats(t *testing.T) {
	dir := t.TempDir()
	fin := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	ecrireCertificat(t, filepath.Join(dir, "live/exemple.org/cert.pem"), "exemple.org", fin)
	ecrireCertificat(t, filepath.Join(dir, "local/interne.crt"), "interne.lan", fin.AddDate(0, 6, 0))
	// Une clé privée rangée par erreur dans un dossier scanné : erreur comptée.
	if err := os.WriteFile(filepath.Join(dir, "local/cle.pem"),
		[]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Lien symbolique vers le même fichier (cas /etc/pve/local) : compté une fois.
	if err := os.Symlink(filepath.Join(dir, "local/interne.crt"), filepath.Join(dir, "local/lien.crt")); err != nil {
		t.Fatal(err)
	}
	c := lireCertificats([]string{
		filepath.Join(dir, "live/*/cert.pem"),
		filepath.Join(dir, "local/*.crt"),
		filepath.Join(dir, "local/*.pem"),
		filepath.Join(dir, "absent/*.pem"),
	}, nil)
	if c.Trouves != 2 || c.Erreurs != 1 || len(c.Liste) != 2 {
		t.Fatalf("obtenu %+v", c)
	}
	if c.Liste[0].CN != "exemple.org" || !c.Liste[0].Fin.Equal(fin) {
		t.Errorf("certificat mal lu : %+v", c.Liste[0])
	}
}

func TestEcrireLireEtReprise(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaut()
	cfg.PareFeu, cfg.Smart = true, true
	cfg.Certificats = nil
	cfg.FichierRoot = filepath.Join(dir, "root.json")
	prog := &progFactices{ipt: []byte(iptablesDrop), scan: []byte(scanSmart),
		disques: map[string][]byte{"/dev/sda": []byte(smartATA)}}

	t0 := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	r := Mesurer(cfg, t0, nil, prog)
	if err := Ecrire(cfg.FichierRoot, r); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cfg.FichierRoot)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("fichier absent ou droits incorrects : %v %v", info, err)
	}
	relu, err := Lire(cfg.FichierRoot)
	if err != nil || relu.PareFeu.Politique != "DROP" || len(relu.Smart) != 1 {
		t.Fatalf("relecture incorrecte : %+v %v", relu, err)
	}
	// 15 min plus tard : SMART n'est pas relu (moins de 30 min), il est repris.
	appels := prog.appelsSmart
	r2 := Mesurer(cfg, t0.Add(15*time.Minute), relu, prog)
	if prog.appelsSmart != appels || len(r2.Smart) != 1 || !r2.SmartLu.Equal(relu.SmartLu) {
		t.Error("SMART aurait dû être repris de la mesure précédente")
	}
	// 31 min plus tard : relu.
	Mesurer(cfg, t0.Add(31*time.Minute), relu, prog)
	if prog.appelsSmart == appels {
		t.Error("SMART aurait dû être relu après 30 min")
	}
}

func TestLireRefuse(t *testing.T) {
	dir := t.TempDir()
	chemin := filepath.Join(dir, "root.json")
	if err := os.WriteFile(chemin, []byte(`{"version":"x","inconnu":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Lire(chemin); err == nil {
		t.Error("un champ inconnu doit être refusé")
	}
}

func TestVerifierProgramme(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "outil")
	if err := os.WriteFile(f, nil, 0o777); err != nil { // #nosec G306 -- test : fichier volontairement trop ouvert
		t.Fatal(err)
	}
	if err := os.Chmod(f, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := verifierProgramme(f); err == nil {
		t.Error("un programme modifiable par tous doit être refusé")
	}
	if err := verifierProgramme(filepath.Join(dir, "absent")); err != errAbsent {
		t.Errorf("programme absent : %v", err)
	}
}

// TestIptablesReel : si on est root et qu'iptables existe (machine de test),
// la vraie commande doit marcher.
func TestIptablesReel(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("nécessite root")
	}
	if _, err := os.Stat(cheminIptables); err != nil {
		t.Skip("iptables absent")
	}
	pf, err := lirePareFeu(programmesReels())
	if err != nil {
		t.Skipf("iptables inutilisable ici : %v", err)
	}
	t.Logf("machine de test : %+v", pf)
}

func FuzzAnalyses(f *testing.F) {
	f.Add([]byte(iptablesDrop))
	f.Add([]byte(nftDrop))
	f.Add([]byte(smartATA))
	f.Fuzz(func(t *testing.T, b []byte) {
		analyserIptables(b)
		analyserNft(b, "ip")
		analyserNft(b, "ip6")
		_, _ = analyserSmart("/dev/sda", b)
	})
}

// Chemins ajoutés dans l'interface (SPEC.md § 21.3) : clés privées sautées,
// lien vers un autre dossier refusé, tube nommé sans blocage.
func TestCertificatsDistants(t *testing.T) {
	dir := t.TempDir()
	autorise := filepath.Join(dir, "etc") + "/"
	ancien := dossierAutorise
	dossierAutorise = func(c string) bool { return strings.HasPrefix(c, autorise) }
	t.Cleanup(func() { dossierAutorise = ancien })

	fin := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	ecrireCertificat(t, filepath.Join(dir, "etc/app/site.pem"), "site.lan", fin)
	ecrireCertificat(t, filepath.Join(dir, "dehors/autre.pem"), "dehors.lan", fin)
	if err := os.WriteFile(filepath.Join(dir, "etc/app/privkey.pem"),
		[]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Lien qui sort du dossier autorisé : jamais lu.
	if err := os.Symlink(filepath.Join(dir, "dehors/autre.pem"), filepath.Join(dir, "etc/app/fuite.pem")); err != nil {
		t.Fatal(err)
	}
	// Tube nommé : ne doit pas bloquer l'assistant.
	if err := syscall.Mkfifo(filepath.Join(dir, "etc/app/tube.pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	fini := make(chan *Certificats, 1)
	go func() { fini <- lireCertificats(nil, []string{filepath.Join(dir, "etc/app/*.pem")}) }()
	var c *Certificats
	select {
	case c = <-fini:
	case <-time.After(5 * time.Second):
		t.Fatal("lecture bloquée sur le tube nommé")
	}
	if c.Trouves != 1 || len(c.Liste) != 1 || c.Liste[0].CN != "site.lan" {
		t.Fatalf("obtenu %+v", c)
	}
	if c.Erreurs != 1 { // le tube
		t.Errorf("erreurs = %d, attendu 1 (le tube)", c.Erreurs)
	}
	// Compte rendu du chemin (12/11) : 4 fichiers trouvés (site, privkey,
	// fuite, tube), 1 lu, 3 écartés.
	if len(c.Motifs) != 1 || c.Motifs[0].Fichiers != 4 || c.Motifs[0].Lus != 1 || c.Motifs[0].Ecartes != 3 {
		t.Errorf("compte rendu : %+v", c.Motifs)
	}
	// Raisons précises : privkey.pem (clé), fuite.pem (lien hors dossier),
	// tube.pem (illisible).
	if m := c.Motifs[0]; m.Cles != 1 || m.HorsDossier != 1 || m.Illisibles != 1 || m.Doubles != 0 {
		t.Errorf("raisons : %+v", m)
	}
	// Chemin sans aucun fichier : compte rendu à zéro (« aucun fichier trouvé »).
	vide := lireCertificats(nil, []string{filepath.Join(dir, "etc/rien/*.crt")})
	if len(vide.Motifs) != 1 || vide.Motifs[0].Fichiers != 0 || vide.Motifs[0].Lus != 0 {
		t.Errorf("chemin vide : %+v", vide.Motifs)
	}
}

func TestMotifsDistants(t *testing.T) {
	dir := t.TempDir()
	chemin := filepath.Join(dir, "config-distante.json")
	doc := `{"temperatures":true,"certificats_ajout":["/etc/nginx/ssl/*.crt","/proc/self/environ.pem",` +
		`"/etc/shadow","/etc/x/privkey.pem","/etc/../root/a.pem","/opt/*/*/*/*.pem"]}`
	if err := os.WriteFile(chemin, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	m, refuses, err := MotifsDistants(chemin)
	if len(m) != 1 || m[0] != "/etc/nginx/ssl/*.crt" || refuses != 5 || err == nil {
		t.Fatalf("obtenu %v, %d refusés, %v", m, refuses, err)
	}
	// Fichier absent : pas d'erreur, rien à lire.
	if m, _, err := MotifsDistants(filepath.Join(dir, "absent.json")); m != nil || err != nil {
		t.Fatalf("absent : %v %v", m, err)
	}
	// Lien symbolique (l'agent tenterait de faire lire un autre fichier à root) : refusé.
	lien := filepath.Join(dir, "lien.json")
	if err := os.Symlink(chemin, lien); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MotifsDistants(lien); err == nil {
		t.Fatal("lien symbolique accepté")
	}
	// Contenu illisible : le message ne contient rien du fichier.
	if err := os.WriteFile(chemin, []byte("root:$6$secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MotifsDistants(chemin); err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "root") {
		t.Fatalf("erreur inattendue : %v", err)
	}
}

// Coût de la lecture des certificats (SPEC § 21) : 20 fichiers par un motif
// local et le même dossier par un motif distant (contrôles en plus).
func BenchmarkCertificats(b *testing.B) {
	dir := b.TempDir()
	for i := 0; i < 20; i++ {
		ecrireCertificat(b, filepath.Join(dir, "etc", "c"+strings.Repeat("x", i)+".pem"), "x.lan", time.Now().AddDate(0, 3, 0))
	}
	ancien := dossierAutorise
	dossierAutorise = func(c string) bool { return strings.HasPrefix(c, dir) }
	b.Cleanup(func() { dossierAutorise = ancien })
	motif := filepath.Join(dir, "etc", "*.pem")
	b.Run("local", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			lireCertificats([]string{motif}, nil)
		}
	})
	b.Run("distant", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			lireCertificats(nil, []string{motif})
		}
	})
}

// Règles de journalisation (SPEC § 136) : préfixes, limite de débit, ufw,
// firewalld ; lecture seule de « iptables -S » et « nft list ruleset ».
func TestJournalPareFeu(t *testing.T) {
	ipt := `-P INPUT DROP
-P FORWARD DROP
-P OUTPUT ACCEPT
-N LOGDROP
-A INPUT -i lo -j ACCEPT
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -j LOG --log-prefix "DROP_IN: " --log-level 4
-A OUTPUT -m limit --limit 10/sec -j LOG --log-prefix "DROP_OUT: "
-A LOGDROP -j NFLOG --nflog-prefix sans_guillemets
`
	pf, err := lirePareFeu(&progFactices{ipt: []byte(ipt), errNft: errAbsent})
	if err != nil {
		t.Fatal(err)
	}
	j := pf.Journal
	if pf.Politique != "DROP" || pf.Regles != 3 || j == nil || j.Regles != 3 || j.SansLimite != 2 ||
		strings.Join(j.Prefixes, "|") != "DROP_IN:|DROP_OUT:|sans_guillemets" || pf.Gestion != "" {
		t.Fatalf("iptables : %+v %+v", pf, j)
	}
	// ufw : chaînes ufw-…, journalisation limitée.
	ufw := `-P INPUT DROP
-N ufw-logging-deny
-A INPUT -j ufw-before-input
-A ufw-logging-deny -m limit --limit 3/min --limit-burst 10 -j LOG --log-prefix "[UFW BLOCK] "
`
	pf, _ = lirePareFeu(&progFactices{ipt: []byte(ufw), errNft: errAbsent})
	if pf.Gestion != "ufw" || pf.Journal.Regles != 1 || pf.Journal.SansLimite != 0 || pf.Journal.Prefixes[0] != "[UFW BLOCK]" {
		t.Errorf("ufw : %+v %+v", pf, pf.Journal)
	}
	// nftables natif (iptables vide) : « log prefix », « limit rate », firewalld.
	nft := `table inet firewalld {
	chain filter_INPUT {
		type filter hook input priority filter + 10; policy drop;
		ct state established,related accept
		limit rate 10/second burst 20 packets log prefix "DROP_IN: " drop
		log prefix "sans limite " drop
		log
	}
}
`
	pf, _ = lirePareFeu(&progFactices{ipt: []byte("-P INPUT ACCEPT\n"), nft: []byte(nft)})
	if pf.Outil != "nftables" || pf.Gestion != "firewalld" || pf.Journal.Regles != 3 || pf.Journal.SansLimite != 2 ||
		strings.Join(pf.Journal.Prefixes, "|") != "DROP_IN:|sans limite" {
		t.Errorf("nftables : %+v %+v", pf, pf.Journal)
	}
	// Aucune journalisation : 0 règle (et non « inconnu »).
	pf, _ = lirePareFeu(&progFactices{ipt: []byte(iptablesDrop), errNft: errAbsent})
	if pf.Journal == nil || pf.Journal.Regles != 0 {
		t.Errorf("sans journalisation : %+v", pf.Journal)
	}
}
