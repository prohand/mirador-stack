// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Réponses façon ESXi 8 (forme relevée sur le simulateur vcsim de
// VMware, raccourcies). Deux pages d'objets : la seconde suit le jeton.
const (
	enveloppe = `<?xml version="1.0" encoding="UTF-8"?><soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><soapenv:Body>%s</soapenv:Body></soapenv:Envelope>`
	serviceXML = `<RetrieveServiceContentResponse xmlns="urn:vim25"><returnval><rootFolder type="Folder">ha-folder-root</rootFolder>` +
		`<propertyCollector type="PropertyCollector">ha-property-collector</propertyCollector><viewManager type="ViewManager">ViewManager</viewManager>` +
		`<about><fullName>VMware ESXi 8.0.2 build-21997540</fullName><apiType>HostAgent</apiType><apiVersion>8.0.2.0</apiVersion></about>` +
		`<sessionManager type="SessionManager">ha-sessionmgr</sessionManager></returnval></RetrieveServiceContentResponse>`
	page1XML = `<RetrievePropertiesExResponse xmlns="urn:vim25"><returnval><token>suite</token>` +
		`<objects><obj type="VirtualMachine">1</obj>` +
		`<propSet><name>name</name><val xsi:type="xsd:string">web &amp; co</val></propSet>` +
		`<propSet><name>config.uuid</name><val xsi:type="xsd:string">564d1111-2222-3333-4444-555566667777</val></propSet>` +
		`<propSet><name>config.template</name><val xsi:type="xsd:boolean">false</val></propSet>` +
		`<propSet><name>config.guestFullName</name><val xsi:type="xsd:string">Debian GNU/Linux 12 (64-bit)</val></propSet>` +
		`<propSet><name>runtime.powerState</name><val xsi:type="VirtualMachinePowerState">poweredOn</val></propSet>` +
		`<propSet><name>runtime.host</name><val type="HostSystem" xsi:type="ManagedObjectReference">ha-host</val></propSet>` +
		`<propSet><name>summary.config.numCpu</name><val xsi:type="xsd:int">4</val></propSet>` +
		`<propSet><name>summary.config.memorySizeMB</name><val xsi:type="xsd:int">8192</val></propSet>` +
		`<propSet><name>summary.quickStats.overallCpuUsage</name><val xsi:type="xsd:int">2400</val></propSet>` +
		`<propSet><name>summary.runtime.maxCpuUsage</name><val xsi:type="xsd:int">9600</val></propSet>` +
		`<propSet><name>summary.quickStats.guestMemoryUsage</name><val xsi:type="xsd:int">2048</val></propSet>` +
		`<propSet><name>guest.toolsRunningStatus</name><val xsi:type="xsd:string">guestToolsRunning</val></propSet>` +
		`<propSet><name>guest.toolsVersionStatus2</name><val xsi:type="xsd:string">guestToolsNeedUpgrade</val></propSet>` +
		`<propSet><name>snapshot</name><val xsi:type="VirtualMachineSnapshotInfo"><currentSnapshot type="VirtualMachineSnapshot">2</currentSnapshot>` +
		`<rootSnapshotList><snapshot type="VirtualMachineSnapshot">1</snapshot><name>avant-maj</name><id>1</id><createTime>2026-11-01T10:00:00.5Z</createTime>` +
		`<state>poweredOn</state><childSnapshotList><snapshot type="VirtualMachineSnapshot">2</snapshot><name>2</name><id>2</id>` +
		`<createTime>2026-12-01T10:00:00Z</createTime><state>poweredOn</state></childSnapshotList></rootSnapshotList></val></propSet></objects>` +
		`<objects><obj type="VirtualMachine">2</obj>` +
		`<propSet><name>name</name><val xsi:type="xsd:string">modele-debian</val></propSet>` +
		`<propSet><name>config.uuid</name><val xsi:type="xsd:string">564d9999</val></propSet>` +
		`<propSet><name>config.template</name><val xsi:type="xsd:boolean">true</val></propSet></objects>` +
		`</returnval></RetrievePropertiesExResponse>`
	page2XML = `<ContinueRetrievePropertiesExResponse xmlns="urn:vim25"><returnval>` +
		`<objects><obj type="VirtualMachine">3</obj>` +
		`<propSet><name>name</name><val xsi:type="xsd:string">ancienne</val></propSet>` +
		`<propSet><name>config.uuid</name><val xsi:type="xsd:string">564d3333</val></propSet>` +
		`<propSet><name>config.guestFullName</name><val xsi:type="xsd:string">Microsoft Windows Server 2016</val></propSet>` +
		`<propSet><name>runtime.powerState</name><val xsi:type="VirtualMachinePowerState">poweredOff</val></propSet>` +
		`<propSet><name>summary.config.numCpu</name><val xsi:type="xsd:int">2</val></propSet></objects>` +
		`<objects><obj type="HostSystem">ha-host</obj>` +
		`<propSet><name>name</name><val xsi:type="xsd:string">esxi-1.lan</val></propSet>` +
		`<propSet><name>summary.hardware.cpuMhz</name><val xsi:type="xsd:int">2400</val></propSet>` +
		`<propSet><name>summary.hardware.numCpuCores</name><val xsi:type="xsd:short">8</val></propSet>` +
		`<propSet><name>summary.hardware.memorySize</name><val xsi:type="xsd:long">68719476736</val></propSet>` +
		`<propSet><name>summary.quickStats.overallCpuUsage</name><val xsi:type="xsd:int">4800</val></propSet>` +
		`<propSet><name>summary.quickStats.overallMemoryUsage</name><val xsi:type="xsd:int">32768</val></propSet></objects>` +
		`<objects><obj type="Datastore">ds-1</obj>` +
		`<propSet><name>summary.name</name><val xsi:type="xsd:string">datastore1</val></propSet>` +
		`<propSet><name>summary.type</name><val xsi:type="xsd:string">VMFS</val></propSet>` +
		`<propSet><name>summary.capacity</name><val xsi:type="xsd:long">1000000000000</val></propSet>` +
		`<propSet><name>summary.freeSpace</name><val xsi:type="xsd:long">250000000000</val></propSet>` +
		`<propSet><name>summary.accessible</name><val xsi:type="xsd:boolean">true</val></propSet></objects>` +
		`</returnval></ContinueRetrievePropertiesExResponse>`
)

func fauteXML(genre string) string {
	return `<soapenv:Fault><faultcode>ServerFaultCode</faultcode><faultstring>refus</faultstring><detail><` + genre +
		`Fault xmlns="urn:vim25" xsi:type="` + genre + `"></` + genre + `Fault></detail></soapenv:Fault>`
}

// hoteTest : faux ESXi. mdp : mot de passe accepté ; ops : opérations
// reçues dans l'ordre ; expirer : la session est refusée une fois.
type hoteTest struct {
	srv     *httptest.Server
	cfg     config.VSphere
	mu      sync.Mutex
	ops     []string
	expirer bool
	corps   []string
	// pannes : réponse imposée une fois à une opération (code, corps).
	pannes map[string][2]string
	suite  string // pages suivantes (vide : page2XML)
}

func nouvelHote(t *testing.T, mdp string) *hoteTest {
	t.Helper()
	h := &hoteTest{}
	h.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		brut, _ := io.ReadAll(r.Body)
		corps := string(brut)
		op := corps[strings.Index(corps, "<soapenv:Body><")+15:]
		op = op[:strings.IndexAny(op, "> ")]
		h.mu.Lock()
		h.ops = append(h.ops, op)
		h.corps = append(h.corps, corps)
		expirer := h.expirer
		if op == "RetrievePropertiesEx" {
			h.expirer = false
		}
		h.mu.Unlock()
		k, _ := r.Cookie("vmware_soap_session")
		repondre := func(code int, s string) {
			w.Header().Set("Content-Type", "text/xml")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, strings.Replace(enveloppe, "%s", s, 1))
		}
		h.mu.Lock()
		panne, enPanne := h.pannes[op]
		delete(h.pannes, op)
		h.mu.Unlock()
		if enPanne {
			code, _ := strconv.Atoi(panne[0])
			repondre(code, panne[1])
			return
		}
		switch op {
		case "RetrieveServiceContent":
			repondre(200, serviceXML)
			return
		case "Login":
			if !strings.Contains(corps, "<password>"+echapper(mdp)+"</password>") {
				repondre(500, fauteXML("InvalidLogin"))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "vmware_soap_session", Value: "jeton-session"})
			repondre(200, `<LoginResponse xmlns="urn:vim25"><returnval><key>s</key></returnval></LoginResponse>`)
			return
		}
		if k == nil || k.Value != "jeton-session" || (expirer && op == "RetrievePropertiesEx") {
			repondre(500, fauteXML("NotAuthenticated"))
			return
		}
		switch op {
		case "CreateContainerView":
			repondre(200, `<CreateContainerViewResponse xmlns="urn:vim25"><returnval type="ContainerView">session[1]v</returnval></CreateContainerViewResponse>`)
		case "RetrievePropertiesEx":
			repondre(200, page1XML)
		case "ContinueRetrievePropertiesEx":
			repondre(200, cmp.Or(h.suite, page2XML))
		case "Logout":
			repondre(200, `<LogoutResponse xmlns="urn:vim25"></LogoutResponse>`)
		default:
			repondre(500, fauteXML("MethodNotFound"))
		}
	}))
	h.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	h.srv.StartTLS()
	t.Cleanup(h.srv.Close)
	ancien := controleLAN
	controleLAN = nil // le serveur de test écoute sur 127.0.0.1
	t.Cleanup(func() { controleLAN = ancien })
	h.cfg = config.VSphere{Machine: "esxi-1", Adresse: h.srv.URL, Utilisateur: "lecture", MotDePasse: mdp}
	return h
}

func (h *hoteTest) operations() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.ops, ",")
}

func TestLectureComplete(t *testing.T) {
	h := nouvelHote(t, "s<e&cret")
	c := nouveauClient(h.cfg)
	r, err := c.Lire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := h.operations(); got != "RetrieveServiceContent,Login,CreateContainerView,RetrievePropertiesEx,ContinueRetrievePropertiesEx" {
		t.Errorf("opérations : %s", got)
	}
	// Le mot de passe est échappé dans le XML (jamais du XML injecté).
	if !strings.Contains(h.corps[1], "<password>s&lt;e&amp;cret</password>") {
		t.Errorf("mot de passe mal échappé : %s", h.corps[1])
	}
	if len(r.VMs) != 3 || len(r.Hotes) != 1 || len(r.Banques) != 1 || r.Produit != "VMware ESXi 8.0.2 build-21997540" || r.API != "HostAgent" {
		t.Fatalf("relevé : %+v", r)
	}
	v := r.VMs[0]
	if v.Nom != "web & co" || !v.EnMarche || v.Coeurs != 4 || v.MemoireMax != 8<<30 || v.Memoire != 2<<30 ||
		v.Outils != "anciens" || v.Systeme != "Debian GNU/Linux 12 (64-bit)" || v.Hote != "ha-host" {
		t.Errorf("VM : %+v", v)
	}
	if v.Instantanes != 2 || !v.PlusAncien.Equal(time.Date(2026, 11, 1, 10, 0, 0, 5e8, time.UTC)) {
		t.Errorf("instantanés : %d, %v", v.Instantanes, v.PlusAncien)
	}
	if h0 := r.Hotes[0]; h0.Nom != "esxi-1.lan" || h0.CPUMaxMHz != 19200 || h0.MemoireMax != 64<<30 {
		t.Errorf("hôte : %+v", h0)
	}
	if len(r.Empreinte) != 64 {
		t.Errorf("empreinte : %q", r.Empreinte)
	}
	// Séries : modèle écarté, VM arrêtée sans mémoire ni processeur.
	b := metrics.NewBatch(64, nil)
	r.Ajouter(b)
	series := map[string]float64{}
	for _, x := range b.Samples {
		cle := x.Name
		for _, l := range x.Labels[:x.N] {
			cle += "|" + l.Name + "=" + l.Value
		}
		series[cle] = x.Value
	}
	for cle, attendu := range map[string]float64{
		"mirador_invite_info|plateforme=esxi|id=564d1111-2222-3333-4444-555566667777|type=vm|nom=web & co|systeme=Debian GNU/Linux 12 (64-bit)|outils=anciens|hote=esxi-1.lan": 1,
		"mirador_invite_cpu_ratio|id=564d1111-2222-3333-4444-555566667777":                         0.25,
		"mirador_invite_instantanes|id=564d1111-2222-3333-4444-555566667777":                       2,
		"mirador_invite_instantane_plus_ancien_horodatage|id=564d1111-2222-3333-4444-555566667777": float64(time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC).Unix()),
		"mirador_invite_en_marche|id=564d3333":                                                     0,
		"mirador_invite_instantanes|id=564d3333":                                                   0,
		"mirador_vsphere_hote_cpu_ratio|hote=esxi-1.lan":                                           0.25,
		"mirador_vsphere_banque_libre_octets|banque=datastore1|genre=VMFS":                         250e9,
		"mirador_vsphere_banque_accessible|banque=datastore1":                                      1,
		"mirador_vsphere_info|produit=VMware ESXi 8.0.2 build-21997540|api=HostAgent":              1,
	} {
		if v, ok := series[cle]; !ok || v != attendu {
			t.Errorf("%s = %v (%v), attendu %v", cle, v, ok, attendu)
		}
	}
	for cle := range series {
		if strings.Contains(cle, "564d9999") {
			t.Errorf("modèle de VM envoyé : %s", cle)
		}
		if strings.HasPrefix(cle, "mirador_invite_memoire_octets|id=564d3333") || strings.HasPrefix(cle, "mirador_invite_cpu_ratio|id=564d3333") {
			t.Errorf("VM arrêtée avec mesure : %s", cle)
		}
	}
	// Deuxième lecture : la session et la vue sont gardées (pas de Login).
	h.mu.Lock()
	h.ops = nil
	h.mu.Unlock()
	if _, err := c.Lire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.operations(); got != "RetrievePropertiesEx,ContinueRetrievePropertiesEx" {
		t.Errorf("2e lecture : %s", got)
	}
	// Session fermée par l'hôte : reprise une fois, sans erreur.
	h.mu.Lock()
	h.ops, h.expirer = nil, true
	h.mu.Unlock()
	if _, err := c.Lire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := h.operations(); got != "RetrievePropertiesEx,RetrieveServiceContent,Login,CreateContainerView,RetrievePropertiesEx,ContinueRetrievePropertiesEx" {
		t.Errorf("reprise : %s", got)
	}
	c.fermer()
	if !strings.HasSuffix(h.operations(), ",Logout") {
		t.Errorf("pas de Logout : %s", h.operations())
	}
}

func TestErreurs(t *testing.T) {
	h := nouvelHote(t, "bon")
	// Mauvais mot de passe.
	cfg := h.cfg
	cfg.MotDePasse = "mauvais"
	_, err := nouveauClient(cfg).Lire(context.Background())
	if Motif(err) != "identifiants" {
		t.Errorf("mauvais mot de passe : %v (%s)", err, Motif(err))
	}
	if strings.Contains(err.Error(), "mauvais") {
		t.Error("mot de passe dans l'erreur")
	}
	// Secret pas déchiffré : aucun Login envoyé.
	cfg.MotDePasse = config.PrefixeSecretChiffre + "AAAA"
	h.ops = nil
	_, err = nouveauClient(cfg).Lire(context.Background())
	if Motif(err) != "secret" || strings.Contains(h.operations(), "Login") {
		t.Errorf("secret : %v, %s", err, h.operations())
	}
	// Empreinte épinglée différente : refus, certificat vu gardé.
	cfg = h.cfg
	cfg.Empreinte = strings.Repeat("a", 64)
	r, err := nouveauClient(cfg).Lire(context.Background())
	if Motif(err) != "empreinte" || r == nil || len(r.Empreinte) != 64 {
		t.Errorf("empreinte : %v, %+v", err, r)
	}
	// Empreinte juste : accepté.
	h256 := sha256.Sum256(h.srv.Certificate().Raw)
	cfg.Empreinte = hex.EncodeToString(h256[:])
	if _, err := nouveauClient(cfg).Lire(context.Background()); err != nil {
		t.Errorf("empreinte juste : %v", err)
	}
	// Hors du LAN : refusé par le vrai contrôle.
	controleLAN = config.ControleLAN
	if _, err := nouveauClient(h.cfg).Lire(context.Background()); Motif(err) != "hors_lan" {
		t.Errorf("hors LAN : %v (%s)", err, Motif(err))
	}
	controleLAN = nil
	if Motif(syscall.ECONNREFUSED) != "refuse" || Motif(errDroits) != "droits" {
		t.Error("motifs")
	}
}

func TestGenreFaute(t *testing.T) {
	for xml, attendu := range map[string]string{
		`<NoPermissionFault xmlns="urn:vim25" xsi:type="NoPermission"><object/></NoPermissionFault>`: "NoPermission",
		`<InvalidLoginFault xmlns="urn:vim25"></InvalidLoginFault>`:                                  "InvalidLogin",
		``: "",
	} {
		var f faute
		f.Detail.Inner = []byte(xml)
		if g := f.genre(); g != attendu {
			t.Errorf("%q → %q", xml, g)
		}
	}
}

func TestInstantanesBornes(t *testing.T) {
	var s strings.Builder
	for i := 0; i < 1500; i++ {
		s.WriteString("<createTime>2026-01-01T00:00:00Z</createTime>")
	}
	if n, _ := instantanes([]byte(s.String())); n != maxInstantan {
		t.Errorf("%d instantanés", n)
	}
	if n, h := instantanes([]byte("<createTime>illisible</createTime>")); n != 0 || !h.IsZero() {
		t.Error("date illisible comptée")
	}
}

func TestTour(t *testing.T) {
	h := nouvelHote(t, "bon")
	var lots []*metrics.Batch
	dernier := ""
	c := nouveauClient(h.cfg)
	if !tour(context.Background(), h.cfg, c, func(b *metrics.Batch) { lots = append(lots, b) }, nil, &dernier) {
		t.Fatal("tour arrêté")
	}
	up := -1.0
	for _, x := range lots[0].Samples {
		if x.Name == "up" {
			up = x.Value
		}
	}
	if up != 1 {
		t.Errorf("up = %v", up)
	}
}

// Un hôte qui répond « à suivre » sans fin avec des pages vides : la lecture
// s'arrête d'elle-même (SPEC § 625), sans attendre le délai de 90 s.
func TestPagesVidesSansFin(t *testing.T) {
	h := nouvelHote(t, "secret")
	h.suite = `<ContinueRetrievePropertiesExResponse xmlns="urn:vim25"><returnval><token>1</token></returnval></ContinueRetrievePropertiesExResponse>`
	ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
	defer fin()
	if _, err := nouveauClient(h.cfg).Lire(ctx); !errors.Is(err, errReponse) {
		t.Errorf("erreur : %v", err)
	}
	if n := strings.Count(h.operations(), "ContinueRetrievePropertiesEx"); n != maxPages {
		t.Errorf("%d pages demandées", n)
	}
}
