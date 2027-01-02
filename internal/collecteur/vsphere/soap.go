// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/epingle"
)

// Client SOAP minimal de l'API vSphere (vim25), écrit à la main avec
// encoding/xml : la bibliothèque officielle (govmomi) ajouterait ~10 Mio
// au binaire pour 5 appels. Un ESXi seul n'a que cette API SOAP (l'API
// REST « /api » n'existe que sur vCenter).
//
// Appels faits, tous en lecture :
//   - RetrieveServiceContent : noms des objets de service ;
//   - Login / Logout : ouverture et fermeture de la session (cookie) ;
//   - CreateContainerView : liste des VM, hôtes et banques de données ;
//   - RetrievePropertiesEx / ContinueRetrievePropertiesEx : propriétés.
//
// La session est gardée d'une lecture à l'autre (un seul Login tant que
// l'hôte ne la ferme pas) : moins de journaux de connexion sur l'ESXi.

// Plafonds.
const (
	tailleMaxReponse = 16 << 20 // une réponse (1 000 VM ≈ 3 Mio)
	maxObjets        = 5000     // VM + hôtes + banques lus en tout
	versionAPI       = "urn:vim25/6.5"
)

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests).
var controleLAN = config.ControleLAN

// Erreurs repérables (motifs envoyés au serveur).
var (
	errIdentifiants = errors.New("vSphere : identifiants refusés")
	errDroits       = errors.New("vSphere : accès interdit (rôle « Lecture seule » à donner au compte)")
	errEmpreinte    = errors.New("certificat de l'hôte différent de l'empreinte épinglée")
	errReponse      = errors.New("vSphere : réponse illisible ou trop grande")
	errSecret       = errors.New("mot de passe vSphere non déchiffré par le serveur")
	errSession      = errors.New("vSphere : session fermée par l'hôte")
	errVue          = errors.New("vSphere : vue des objets disparue")
)

// moref : référence d'objet géré (<x type="VirtualMachine">vm-12</x>).
type moref struct {
	Type   string `xml:"type,attr"`
	Valeur string `xml:",chardata"`
}

// service : ce que donne RetrieveServiceContent.
type service struct {
	RootFolder        moref `xml:"rootFolder"`
	PropertyCollector moref `xml:"propertyCollector"`
	ViewManager       moref `xml:"viewManager"`
	SessionManager    moref `xml:"sessionManager"`
	About             struct {
		FullName   string `xml:"fullName"`
		Version    string `xml:"version"`
		APIType    string `xml:"apiType"` // HostAgent (ESXi) ou VirtualCenter
		APIVersion string `xml:"apiVersion"`
	} `xml:"about"`
}

// client : connexion à un hôte, gardée entre deux lectures.
type client struct {
	cfg      config.VSphere
	http     *http.Client
	epingle  *epingle.Epingle // empreinte réglée, ou premier certificat vu gardé
	cookie   string           // vmware_soap_session
	connecte bool             // Login réussi : une session est ouverte sur l'hôte
	svc      *service
	vue      string            // ContainerView créée (gardée avec la session)
	uuids    map[string]string // référence d'une VM → dernier uuid lu
}

// nouveauClient : TLS 1.2 au moins ; certificat épinglé si une empreinte
// est réglée, sinon certificat fait maison d'ESXi accepté, relevé pour
// pouvoir l'épingler, et le premier vu gardé tant que le client vit
// (revue du 16/12) ; pas de proxy ni de redirection ;
// adresse du LAN seulement. Mêmes règles que les cartes de gestion.
func nouveauClient(cfg config.VSphere) *client {
	c := &client{cfg: cfg}
	c.epingle = epingle.Nouvelle(cfg.Empreinte, true, errEmpreinte)
	tlsCfg := c.epingle.TLS()
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	c.http = &http.Client{Timeout: 40 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: tlsCfg,
			MaxIdleConns: 1, MaxConnsPerHost: 1, IdleConnTimeout: 20 * time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c
}

// echapper : texte sûr dans le XML envoyé (identifiants, références).
func echapper(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// faute : erreur SOAP (soapenv:Fault). Le type précis est le nom du
// premier élément de <detail> (InvalidLoginFault, NoPermissionFault…).
type faute struct {
	Message string `xml:"faultstring"`
	Detail  struct {
		Inner []byte `xml:",innerxml"`
	} `xml:"detail"`
}

// genre : nom du type de faute (« InvalidLogin », « NoPermission »…).
func (f faute) genre() string {
	d := xml.NewDecoder(bytes.NewReader(f.Detail.Inner))
	for {
		tok, err := d.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok {
			// <InvalidLoginFault xsi:type="InvalidLogin"> : le type est
			// dans xsi:type, sinon dans le nom de l'élément.
			for _, a := range se.Attr {
				if a.Name.Local == "type" {
					_, t, _ := strings.Cut(a.Value, ":")
					if t == "" {
						t = a.Value
					}
					return t
				}
			}
			return strings.TrimSuffix(se.Name.Local, "Fault")
		}
	}
}

// appel : une requête SOAP ; corps : contenu de <soapenv:Body> ; v reçoit
// le premier élément du corps de la réponse.
func (c *client) appel(ctx context.Context, corps string, v any) error {
	env := `<?xml version="1.0" encoding="UTF-8"?><soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns="urn:vim25"><soapenv:Body>` + corps + `</soapenv:Body></soapenv:Envelope>`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.cfg.Adresse, "/")+"/sdk", strings.NewReader(env))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", versionAPI)
	req.Header.Set("User-Agent", "mirador-collector")
	if c.cookie != "" {
		req.Header.Set("Cookie", "vmware_soap_session="+c.cookie)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for _, k := range resp.Cookies() {
		if k.Name == "vmware_soap_session" && k.Value != "" {
			c.cookie = k.Value
		}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusInternalServerError {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode == http.StatusUnauthorized {
			return errIdentifiants
		}
		if resp.StatusCode == http.StatusForbidden {
			return errDroits
		}
		return fmt.Errorf("vSphere → HTTP %d", resp.StatusCode)
	}
	// Lecture au fil de l'eau (une seule passe, sans copie de la réponse) :
	// premier élément de <Body>, faute ou réponse. Au-delà de
	// tailleMaxReponse, le XML coupé est illisible : errReponse.
	d := xml.NewDecoder(&balisesCourtes{r: io.LimitReader(resp.Body, tailleMaxReponse)})
	premier, err := premierDuCorps(d)
	if err != nil {
		return errReponse
	}
	if premier.Name.Local == "Fault" {
		var f faute
		if d.DecodeElement(&f, &premier) != nil {
			return errReponse
		}
		switch f.genre() {
		case "InvalidLogin", "InvalidLocale":
			return errIdentifiants
		case "NoPermission", "NotSupported":
			return errDroits
		case "NotAuthenticated":
			// Session fermée par l'hôte : la lecture reprend avec une
			// nouvelle session.
			return errSession
		case "ManagedObjectNotFound":
			// Vue disparue, session encore ouverte : seule la vue est
			// recréée (revue du 16/12, SPEC § 230 : un nouveau Login
			// laissait l'ancienne session ouverte sur l'hôte).
			return errVue
		}
		return fmt.Errorf("vSphere : %s", court(f.Message))
	}
	if v == nil {
		return nil
	}
	if d.DecodeElement(v, &premier) != nil {
		return errReponse
	}
	return nil
}

// balisesCourtes : lecture arrêtée à une balise de plus de maxEgal attributs.
// Le décodeur les garde tous en mémoire : 16 Mio d'attributs en prenaient
// plusieurs centaines (SPEC § 625). Un « < » n'existe pas dans un attribut (le
// décodeur le refuse), il suffit donc de compter les « = » depuis le dernier.
type balisesCourtes struct {
	r io.Reader
	n int
}

const maxEgal = 10_000 // VMware en met trois par balise

func (x *balisesCourtes) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	for _, c := range p[:n] {
		switch c {
		case '<':
			x.n = 0
		case '=':
			if x.n++; x.n > maxEgal {
				return 0, errReponse
			}
		}
	}
	return n, err
}

// premierDuCorps : premier élément dans <soapenv:Body>.
func premierDuCorps(d *xml.Decoder) (xml.StartElement, error) {
	dansCorps := false
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		if se, ok := tok.(xml.StartElement); ok {
			if dansCorps {
				return se, nil
			}
			dansCorps = se.Name.Local == "Body"
		}
	}
}

// court : message d'erreur de l'hôte borné (journal).
func court(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// ouvrir : service, Login et vue des objets, si pas déjà faits.
//
// Revue du 16/12, SPEC § 230 : un Login n'est refait que si la session est
// perdue (connecte faux). Avant, une vue manquante (erreur réseau pendant
// une lecture, création de la vue refusée…) relançait un Login sans
// Logout : les sessions s'accumulaient sur vCenter jusqu'à leur expiration
// (30 min par défaut), au risque d'atteindre sa limite de sessions.
func (c *client) ouvrir(ctx context.Context) error {
	if c.svc == nil {
		var r struct {
			Service service `xml:"returnval"`
		}
		if err := c.appel(ctx, `<RetrieveServiceContent><_this type="ServiceInstance">ServiceInstance</_this></RetrieveServiceContent>`, &r); err != nil {
			return err
		}
		if r.Service.SessionManager.Valeur == "" || r.Service.PropertyCollector.Valeur == "" || r.Service.ViewManager.Valeur == "" {
			return errReponse
		}
		c.svc = &r.Service
	}
	if !c.connecte {
		if strings.HasPrefix(c.cfg.MotDePasse, config.PrefixeSecretChiffre) {
			return errSecret
		}
		c.cookie, c.vue = "", ""
		err := c.appel(ctx, `<Login><_this type="SessionManager">`+echapper(c.svc.SessionManager.Valeur)+`</_this><userName>`+
			echapper(c.cfg.Utilisateur)+`</userName><password>`+echapper(c.cfg.MotDePasse)+`</password></Login>`, nil)
		if err != nil {
			c.cookie = ""
			return err
		}
		c.connecte = true
	}
	if c.vue == "" {
		var r struct {
			Vue moref `xml:"returnval"`
		}
		err := c.appel(ctx, `<CreateContainerView><_this type="ViewManager">`+echapper(c.svc.ViewManager.Valeur)+`</_this>`+
			`<container type="Folder">`+echapper(c.svc.RootFolder.Valeur)+`</container>`+
			`<type>VirtualMachine</type><type>HostSystem</type><type>Datastore</type><recursive>true</recursive></CreateContainerView>`, &r)
		if err != nil {
			return err
		}
		if r.Vue.Valeur == "" {
			return errReponse
		}
		c.vue = r.Vue.Valeur
	}
	return nil
}

// Propriétés lues, par type d'objet. Seulement des résumés : pas de
// « config » entier (des dizaines de Kio par VM).
var proprietes = map[string][]string{
	"VirtualMachine": {"name", "config.uuid", "config.template", "config.guestFullName", "guest.guestFullName",
		"runtime.powerState", "runtime.host", "summary.config.numCpu", "summary.config.memorySizeMB",
		"summary.quickStats.overallCpuUsage", "summary.quickStats.guestMemoryUsage", "summary.runtime.maxCpuUsage",
		"guest.toolsRunningStatus", "guest.toolsVersionStatus2", "snapshot"},
	"HostSystem": {"name", "summary.hardware.cpuMhz", "summary.hardware.numCpuCores", "summary.hardware.memorySize",
		"summary.quickStats.overallCpuUsage", "summary.quickStats.overallMemoryUsage", "summary.config.product.fullName"},
	"Datastore": {"summary.name", "summary.type", "summary.capacity", "summary.freeSpace", "summary.accessible"},
}

// propriete : une propriété lue.
type propriete struct {
	Nom string `xml:"name"`
	Val valeur `xml:"val"`
}

// valeur : texte d'une propriété simple ; pour l'arbre « snapshot », le
// nombre d'instantanés et la date du plus ancien (chaque nœud a un
// createTime). Lue au fil de l'eau : pas de copie du XML de l'arbre.
type valeur struct {
	Texte       string
	Instantanes int
	PlusAncien  time.Time
}

func (v *valeur) UnmarshalXML(d *xml.Decoder, debut xml.StartElement) error {
	var texte strings.Builder
	profondeur, dansDate := 0, false
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			profondeur++
			dansDate = t.Name.Local == "createTime"
		case xml.EndElement:
			if profondeur == 0 {
				v.Texte = texte.String()
				return nil
			}
			profondeur--
			dansDate = false
		case xml.CharData:
			switch {
			case profondeur == 0:
				if texte.Len() < 4096 {
					texte.Write(t)
				}
			case dansDate && v.Instantanes < maxInstantan:
				if h, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(t))); err == nil {
					v.Instantanes++
					if v.PlusAncien.IsZero() || h.Before(v.PlusAncien) {
						v.PlusAncien = h
					}
				}
				dansDate = false
			}
		}
	}
}

// listeXML : éléments répétés, bornés pendant le décodage (appelé une fois
// par élément) ; au-delà de maxObjets + 1, sautés. Une réponse de 16 Mio de
// « <objects/> » prenait près de 100 Mio (revue du 22/12, SPEC § 285).
type listeXML[T any] []T

func (l *listeXML[T]) UnmarshalXML(d *xml.Decoder, debut xml.StartElement) error {
	if len(*l) > maxObjets {
		return d.Skip()
	}
	var v T
	if err := d.DecodeElement(&v, &debut); err != nil {
		return err
	}
	*l = append(*l, v)
	return nil
}

// objet : un objet lu et ses propriétés.
type objet struct {
	Ref   moref               `xml:"obj"`
	Props listeXML[propriete] `xml:"propSet"`
}

// resultat : RetrievePropertiesEx / ContinueRetrievePropertiesEx.
type resultat struct {
	R *struct {
		Jeton  string          `xml:"token"`
		Objets listeXML[objet] `xml:"objects"`
	} `xml:"returnval"`
}

const maxPages = 200

// lireObjets : propriétés de toutes les VM, hôtes et banques de la vue,
// par pages de 500 objets (maxObjets en tout).
func (c *client) lireObjets(ctx context.Context) ([]objet, error) {
	var spec strings.Builder
	spec.WriteString(`<RetrievePropertiesEx><_this type="PropertyCollector">` + echapper(c.svc.PropertyCollector.Valeur) + `</_this><specSet>`)
	for _, t := range []string{"VirtualMachine", "HostSystem", "Datastore"} {
		spec.WriteString(`<propSet><type>` + t + `</type>`)
		for _, p := range proprietes[t] {
			spec.WriteString(`<pathSet>` + p + `</pathSet>`)
		}
		spec.WriteString(`</propSet>`)
	}
	spec.WriteString(`<objectSet><obj type="ContainerView">` + echapper(c.vue) + `</obj><skip>true</skip>` +
		`<selectSet xsi:type="TraversalSpec"><name>vue</name><type>ContainerView</type><path>view</path><skip>false</skip></selectSet></objectSet>` +
		`</specSet><options><maxObjects>500</maxObjects></options></RetrievePropertiesEx>`)
	var r resultat
	if err := c.appel(ctx, spec.String(), &r); err != nil {
		return nil, err
	}
	var tous []objet
	for page := 1; r.R != nil; page++ {
		tous = append(tous, r.R.Objets...)
		// maxPages : des pages vides toujours « à suivre » ne finiraient jamais (SPEC § 625).
		if len(tous) > maxObjets || page > maxPages {
			return nil, errReponse
		}
		jeton := r.R.Jeton
		if jeton == "" {
			break
		}
		r = resultat{}
		if err := c.appel(ctx, `<ContinueRetrievePropertiesEx><_this type="PropertyCollector">`+echapper(c.svc.PropertyCollector.Valeur)+
			`</_this><token>`+echapper(jeton)+`</token></ContinueRetrievePropertiesEx>`, &r); err != nil {
			return nil, err
		}
	}
	return tous, nil
}

// fermer : Logout (la session ne reste pas ouverte sur l'hôte).
func (c *client) fermer() {
	c.deconnecter()
	c.http.CloseIdleConnections()
}

// deconnecter : Logout de la session ouverte (au mieux, 5 s au plus), puis
// session oubliée.
func (c *client) deconnecter() {
	if c.connecte && c.svc != nil {
		ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.appel(ctx, `<Logout><_this type="SessionManager">`+echapper(c.svc.SessionManager.Valeur)+`</_this></Logout>`, nil)
		fin()
	}
	c.cookie, c.vue, c.connecte = "", "", false
}
