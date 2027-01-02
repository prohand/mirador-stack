// SPDX-License-Identifier: GPL-3.0-or-later

// Package rapportsmail lit les rapports que les grands fournisseurs (Google,
// Microsoft, Yahoo…) envoient chaque jour sur les mails partis au nom de vos
// domaines (SPEC § 381) : DMARC (RFC 7489) et TLS (RFC 8460). Ils arrivent par
// une boîte dédiée (IMAP, lecture seule), par Stalwart, ou à la main.
package rapportsmail

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/netip"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limites : ces fichiers viennent d'inconnus.
const (
	TailleMax    = 10 << 20 // reçu
	tailleClaire = 20 << 20 // une fois décompressé, en tout
	maxSources   = 5000
	maxEchecs    = 200
	maxParts     = 50
	profondeur   = 5
	maxBalises   = 400_000 // XML : « < »
	maxValeurs   = 200_000 // JSON : « { » et « , »
	// SPEC § 625 : un rapport honnête en est très loin.
	maxMorceau   = 64 << 10  // XML : une balise avec ses attributs, un commentaire, un texte
	maxAttributs = 20_000    // XML : en tout
	maxEntetes   = 256 << 10 // mail : tous ses en-têtes
	maxTypeMail  = 64 << 10  // mail : un en-tête Content-Type
	maxMorceaux  = 500       // mail : parties regardées, textes et parties vides compris
)

// Genres de rapport.
const (
	DMARC = "dmarc"
	TLS   = "tls"
)

// Rapport reçu.
type Rapport struct {
	Genre      string
	Organisme  string // qui l'a écrit
	Numero     string
	Domaine    string // le vôtre
	Debut, Fin int64
	Politique  string // DMARC demandée : none, quarantine, reject
	Sources    []Source
	Liaisons   []Liaison
}

// Source : une adresse qui a envoyé en votre nom.
type Source struct {
	IP        string
	N         int
	DKIM, SPF bool   // valables, et du bon domaine
	Sort      string // none, quarantine, reject
	De        string // domaine montré au destinataire
	Signe     string // domaines signés et enveloppe, pour comprendre
}

// Liaison : connexions chiffrées vers un de vos serveurs.
type Liaison struct {
	Genre            string // sts, tlsa, no-policy-found
	MX               string
	Reussies, Ratees int
	Echecs           []EchecTLS
}

// EchecTLS : une raison, et combien de fois.
type EchecTLS struct {
	Raison string `json:"raison"`
	MX     string `json:"mx,omitempty"`
	IP     string `json:"ip,omitempty"`
	N      int    `json:"n"`
}

// nettoyer : textes d'inconnus, ramenés à ce qu'ils doivent être. faux : rien
// à garder.
func (r *Rapport) nettoyer() bool {
	r.Organisme, r.Numero, r.Domaine = court(r.Organisme, 100), court(r.Numero, 200), domaine(r.Domaine)
	r.Politique = mot(r.Politique, "none", "quarantine", "reject")
	bonnes := r.Sources[:0]
	for _, s := range r.Sources[:min(len(r.Sources), maxSources)] {
		ip, err := netip.ParseAddr(strings.TrimSpace(s.IP))
		if err != nil || ip.Zone() != "" {
			continue
		}
		s.IP, s.De, s.Signe, s.Sort = ip.Unmap().String(), domaine(s.De), court(s.Signe, 300), mot(s.Sort, "none", "quarantine", "reject")
		bonnes = append(bonnes, s)
	}
	r.Sources = bonnes
	r.Liaisons = r.Liaisons[:min(len(r.Liaisons), maxParts)]
	for i := range r.Liaisons {
		l := &r.Liaisons[i]
		l.Genre, l.MX = mot(l.Genre, "sts", "tlsa", "no-policy-found"), court(l.MX, 300)
		l.Echecs = l.Echecs[:min(len(l.Echecs), maxEchecs)]
		for k := range l.Echecs {
			e := &l.Echecs[k]
			e.Raison, e.MX, e.IP = court(e.Raison, 60), court(e.MX, 253), court(e.IP, 45)
		}
	}
	return r.Domaine != "" && r.Organisme != "" && r.Fin > 0
}

var (
	errPasRapport = errors.New("pas un rapport DMARC ou TLS")
	errTropGros   = errors.New("fichier trop gros une fois décompressé")
)

// Fichier : rapport brut, compressé, ou message entier.
func Fichier(b []byte) ([]*Rapport, error) {
	l, err := (&lecteur{reste: tailleClaire}).fichier(b, 0)
	if err == nil && len(l) == 0 {
		err = errPasRapport
	}
	return l, err
}

// lecteur : octets encore permis une fois décompressés, tous niveaux et tous
// fichiers compris. Quelques kilo-octets peuvent en contenir des milliards.
type lecteur struct {
	reste int
	vues  int // parties de mail déjà regardées
}

func (x *lecteur) fichier(b []byte, n int) ([]*Rapport, error) {
	if n > profondeur {
		return nil, errPasRapport
	}
	nu := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), " \t\r\n")
	switch {
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, errors.New("fichier compressé abîmé")
		}
		z.Multistream(false) // ce qui suit (souvent des zéros) n'est pas à lire
		c, err := x.clair(z)
		if err != nil {
			return nil, err
		}
		return x.fichier(c, n+1)
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		if bytes.Count(b, []byte("PK\x01\x02")) > maxParts { // compté avant : la liste des noms peut remplir la mémoire
			return nil, errors.New("fichier compressé abîmé")
		}
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil || len(z.File) > maxParts {
			return nil, errors.New("fichier compressé abîmé")
		}
		return x.plusieurs(len(z.File), func(i int) ([]byte, error) {
			f, err := z.File[i].Open()
			if err != nil {
				return nil, err
			}
			defer f.Close()
			return x.clair(f)
		}, n)
	case bytes.HasPrefix(nu, []byte("<")):
		r, err := lireDMARC(nu)
		if err != nil {
			return nil, err
		}
		return []*Rapport{r}, nil
	case bytes.HasPrefix(nu, []byte("{")):
		return lireTLS(nu)
	}
	return x.message(b, n)
}

// clair décompresse, sans se laisser remplir la mémoire.
func (x *lecteur) clair(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(x.reste)+1))
	x.reste = max(0, x.reste-len(b))
	switch {
	case x.reste == 0:
		return nil, errTropGros
	case err != nil:
		return nil, errors.New("fichier compressé abîmé")
	}
	return b, nil
}

// plusieurs : un fichier qui n'est pas un rapport (texte du message) ne gêne
// pas les autres.
func (x *lecteur) plusieurs(nb int, un func(int) ([]byte, error), n int) (l []*Rapport, err error) {
	for i := range nb {
		b, e := un(i)
		var r []*Rapport
		if e == nil {
			r, e = x.fichier(b, n+1)
		}
		if l = append(l, r...); errors.Is(e, errTropGros) {
			return l, e
		}
		if e != nil && !errors.Is(e, errPasRapport) {
			err = e
		}
	}
	if len(l) > 0 {
		err = nil
	}
	return l, err
}

// message : pièces jointes d'un mail.
func (x *lecteur) message(b []byte, n int) ([]*Rapport, error) {
	if !entetesCourts(b) {
		return nil, errPasRapport
	}
	m, err := mail.ReadMessage(bytes.NewReader(b))
	if err != nil {
		return nil, errPasRapport
	}
	parts, err := x.pieces(textproto.MIMEHeader(m.Header), m.Body, 0)
	if err != nil {
		return nil, err
	}
	return x.plusieurs(len(parts), func(i int) ([]byte, error) { return parts[i], nil }, n)
}

// entetesCourts : les en-têtes d'un mail finissent à la première ligne vide.
func entetesCourts(b []byte) bool {
	b = b[:min(len(b), maxEntetes)]
	return bytes.Contains(b, []byte("\n\n")) || bytes.Contains(b, []byte("\n\r\n"))
}

func (x *lecteur) pieces(h textproto.MIMEHeader, corps io.Reader, n int) (l [][]byte, err error) {
	if x.vues++; x.vues > maxMorceaux || len(h.Get("Content-Type")) > maxTypeMail {
		return nil, errPasRapport
	}
	genre, p, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil && genre == "" {
		genre = "text/plain"
	}
	if strings.HasPrefix(genre, "multipart/") && p["boundary"] != "" {
		if n > profondeur {
			return nil, errPasRapport
		}
		r := multipart.NewReader(corps, p["boundary"])
		for len(l) < maxParts {
			p, err := r.NextRawPart()
			if err != nil { // fin, ou message coupé : ce qui est lu compte
				break
			}
			y, err := x.pieces(p.Header, p, n+1)
			if err != nil {
				return nil, err
			}
			l = append(l, y...)
		}
		return l, nil
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		corps = base64.NewDecoder(base64.StdEncoding, corps)
	case "quoted-printable":
		corps = quotedprintable.NewReader(corps)
	}
	b, err := io.ReadAll(io.LimitReader(corps, TailleMax))
	if err != nil && len(b) == 0 || strings.HasPrefix(genre, "text/plain") && !peutEtre(b) {
		return nil, nil // texte du message
	}
	// Un message dans un message : chaque étage en garde une copie.
	if x.reste -= len(b); x.reste <= 0 {
		return nil, errTropGros
	}
	return [][]byte{b}, nil
}

// peutEtre un rapport, même annoncé comme du texte.
func peutEtre(b []byte) bool {
	nu := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(b, []byte("\x1f\x8b")) || bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(nu, []byte("<")) || bytes.HasPrefix(nu, []byte("{"))
}

// --- DMARC ---------------------------------------------------------------------

type metaDMARC struct {
	Organisme string `xml:"org_name"`
	Mail      string `xml:"email"`
	Numero    string `xml:"report_id"`
	Debut     string `xml:"date_range>begin"`
	Fin       string `xml:"date_range>end"`
}

type ligneDMARC struct {
	IP   string `xml:"row>source_ip"`
	N    string `xml:"row>count"`
	Sort string `xml:"row>policy_evaluated>disposition"`
	DKIM string `xml:"row>policy_evaluated>dkim"`
	SPF  string `xml:"row>policy_evaluated>spf"`
	De   string `xml:"identifiers>header_from"`
	Sig  []struct {
		Domaine  string `xml:"domain"`
		Resultat string `xml:"result"`
	} `xml:"auth_results>dkim"`
	Chemin []struct {
		Domaine  string `xml:"domain"`
		Resultat string `xml:"result"`
	} `xml:"auth_results>spf"`
}

func (l ligneDMARC) source() Source {
	s := Source{IP: l.IP, N: borne(entier(l.N)), DKIM: passe(l.DKIM), SPF: passe(l.SPF), Sort: l.Sort, De: l.De}
	var signe []string
	for _, y := range l.Sig[:min(len(l.Sig), 5)] {
		signe = append(signe, "DKIM "+y.Domaine+" "+y.Resultat)
	}
	for _, y := range l.Chemin[:min(len(l.Chemin), 2)] {
		signe = append(signe, "SPF "+y.Domaine+" "+y.Resultat)
	}
	s.Signe = strings.Join(signe, ", ")
	return s
}

// xmlBorne : XML d'un inconnu. Le décodeur de Go garde en mémoire une balise
// entière, avec tous ses attributs : 29 Ko compressés en contenaient assez pour
// prendre 500 Mo (SPEC § 625). Les octets sont donc comptés un par un pendant la
// lecture, et elle s'arrête au premier morceau trop long : rien à deviner sur
// les guillemets, les commentaires ou les CDATA, c'est le décodeur qui les lit.
type xmlBorne struct {
	b         []byte
	d         *xml.Decoder
	lus       int // dans le morceau en cours
	attributs int
}

func decodeurXML(b []byte) *xml.Decoder {
	x := &xmlBorne{b: b}
	x.d = xml.NewDecoder(x)
	x.d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // déjà fait
	x.d.Strict = false
	d := xml.NewTokenDecoder(x)
	d.Strict = false
	return d
}

// ReadByte : le décodeur lit octet par octet, sans rien prendre d'avance.
func (x *xmlBorne) ReadByte() (byte, error) {
	if len(x.b) == 0 {
		return 0, io.EOF
	}
	if x.lus++; x.lus > maxMorceau {
		return 0, errTropGros
	}
	c := x.b[0]
	x.b = x.b[1:]
	return c, nil
}

// Read : demandé par xml.NewDecoder, jamais appelé puisque ReadByte existe.
func (x *xmlBorne) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c, err := x.ReadByte()
	if err != nil {
		return 0, err
	}
	p[0] = c
	return 1, nil
}

// Token : un morceau (balise, texte, commentaire…).
func (x *xmlBorne) Token() (xml.Token, error) {
	x.lus = 0
	t, err := x.d.RawToken()
	if e, ok := t.(xml.StartElement); ok {
		if x.attributs += len(e.Attr); x.attributs > maxAttributs {
			return nil, errTropGros
		}
	}
	return t, err
}

// abime : seule la taille mérite d'être dite, le reste n'est pas un rapport.
func abime(err error) error {
	if errors.Is(err, errTropGros) {
		return errTropGros
	}
	return errPasRapport
}

func lireDMARC(b []byte) (*Rapport, error) {
	if bytes.Count(b, []byte("<")) > maxBalises { // compté avant : une fois lu, il serait trop tard
		return nil, errTropGros
	}
	if !utf8.Valid(b) { // ISO-8859-1
		if len(b) > tailleClaire/4 {
			return nil, errTropGros
		}
		l := make([]byte, 0, len(b)+len(b)/8)
		for _, c := range b {
			l = utf8.AppendRune(l, rune(c))
		}
		b = l
	}
	d := decodeurXML(b)
	r := &Rapport{Genre: DMARC}
	for lus, racine := 0, false; lus < maxSources; {
		x, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, abime(err)
		}
		e, ok := x.(xml.StartElement)
		if !ok {
			continue
		}
		if !racine { // « feedback »
			racine = true
			continue
		}
		switch e.Name.Local {
		case "report_metadata":
			var m metaDMARC
			err = d.DecodeElement(&m, &e)
			r.Organisme, r.Numero, r.Debut, r.Fin = premier(m.Organisme, m.Mail), m.Numero, entier(m.Debut), entier(m.Fin)
		case "policy_published":
			var p struct {
				Domaine string `xml:"domain"`
				P       string `xml:"p"`
			}
			err = d.DecodeElement(&p, &e)
			r.Domaine, r.Politique = p.Domaine, p.P
		case "record":
			var l ligneDMARC
			lus, err = lus+1, d.DecodeElement(&l, &e)
			r.Sources = append(r.Sources, l.source())
		default:
			err = d.Skip()
		}
		if err != nil {
			return nil, abime(err)
		}
	}
	if !r.nettoyer() {
		return nil, errPasRapport
	}
	return r, nil
}

func passe(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "pass") }

// --- TLS -----------------------------------------------------------------------

// dateTLS : certains oublient le fuseau (« Z »).
type dateTLS struct{ time.Time }

func (d *dateTLS) UnmarshalJSON(b []byte) (err error) {
	s := strings.Trim(string(b), `"`)
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if d.Time, err = time.Parse(f, s); err == nil {
			return nil
		}
	}
	return err
}

func lireTLS(b []byte) ([]*Rapport, error) {
	var x struct {
		Organisme string `json:"organization-name"`
		Dates     struct {
			Debut dateTLS `json:"start-datetime"`
			Fin   dateTLS `json:"end-datetime"`
		} `json:"date-range"`
		Numero     string `json:"report-id"`
		Politiques []struct {
			P struct {
				Genre   string          `json:"policy-type"`
				Domaine string          `json:"policy-domain"`
				MX      json.RawMessage `json:"mx-host"` // un nom, ou une liste
			} `json:"policy"`
			Total struct {
				Reussies int64 `json:"total-successful-session-count"`
				Ratees   int64 `json:"total-failure-session-count"`
			} `json:"summary"`
			Echecs []struct {
				Raison string `json:"result-type"`
				IP     string `json:"sending-mta-ip"`
				MX     string `json:"receiving-mx-hostname"`
				N      int64  `json:"failed-session-count"`
			} `json:"failure-details"`
		} `json:"policies"`
	}
	if bytes.Count(b, []byte("{"))+bytes.Count(b, []byte(",")) > maxValeurs {
		return nil, errTropGros
	}
	if json.Unmarshal(b, &x) != nil || x.Organisme == "" || len(x.Politiques) == 0 || x.Dates.Fin.IsZero() {
		return nil, errPasRapport
	}
	par := map[string]*Rapport{} // un rapport par domaine
	var l []*Rapport
	for _, p := range x.Politiques[:min(len(x.Politiques), maxParts)] {
		d := domaine(p.P.Domaine)
		r := par[d]
		if r == nil {
			r = &Rapport{Genre: TLS, Organisme: x.Organisme, Numero: x.Numero, Domaine: d, Debut: x.Dates.Debut.Unix(), Fin: x.Dates.Fin.Unix()}
			par[d], l = r, append(l, r)
		}
		var mx []string
		if json.Unmarshal(p.P.MX, &mx) != nil {
			var un string
			_ = json.Unmarshal(p.P.MX, &un)
			mx = []string{un}
		}
		y := Liaison{Genre: p.P.Genre, MX: strings.Join(mx, ", "), Reussies: borne(p.Total.Reussies), Ratees: borne(p.Total.Ratees)}
		for _, e := range p.Echecs {
			y.Echecs = append(y.Echecs, EchecTLS{Raison: e.Raison, MX: e.MX, IP: e.IP, N: borne(e.N)})
		}
		r.Liaisons = append(r.Liaisons, y)
	}
	if l = slices.DeleteFunc(l, func(r *Rapport) bool { return !r.nettoyer() }); len(l) == 0 {
		return nil, errPasRapport
	}
	return l, nil
}

// --- Outils --------------------------------------------------------------------

// court : texte d'un inconnu, sur une ligne, jamais plus long que n.
func court(s string, n int) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool { return r <= ' ' || r == 0x7f }), " ")
	for len(s) > n {
		_, k := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-k]
	}
	return s
}

func domaine(s string) string {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if len(s) > 253 || strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) {
		return ""
	}
	return s
}

func mot(s string, permis ...string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, p := range permis {
		if s == p {
			return s
		}
	}
	return ""
}

func premier(l ...string) string {
	for _, x := range l {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func entier(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func borne(n int64) int { return int(min(max(n, 0), 1_000_000_000)) }
