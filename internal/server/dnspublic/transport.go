// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/publicsuffix"

	"mirador-stack/internal/adresses"
)

// Protections de la livraison des mails (SPEC § 378) : MTA-STS et DANE
// (chiffrement obligatoire), TLS-RPT (rapports), DNSSEC. Toutes facultatives :
// absentes, ce n'est pas une faute. Mal faites, des mails se perdent.

const (
	typeDS   dnsmessage.Type = 43
	typeTLSA dnsmessage.Type = 52
)

// Question : enregistrements que le système ne sait pas demander.
type Question func(ctx context.Context, nom string, genre dnsmessage.Type) ([][]byte, error)

var facultatif = Point{Texte: "absent (facultatif)"}

// mtaSTS : le nom _mta-sts et le fichier servi en HTTPS doivent aller ensemble.
func (s *Suivi) mtaSTS(ctx context.Context, d string, mx []string) (p Point) {
	brut, err := s.txt(ctx, "_mta-sts."+d)
	if err != nil {
		return Point{Texte: pasDeReponse}
	}
	l := debute(brut, "v=STSv1")
	if len(l) == 0 {
		return facultatif
	}
	p = Point{Etat: Attention, Detail: couper(l[0], 300), valeur: l[0]}
	if len(l) > 1 {
		p.Texte = "écrit deux fois : aucun des deux ne compte"
		return p
	}
	politique, err := s.politiqueSTS(ctx, d)
	if err != nil && !errors.Is(err, errSTS) { // panne d'un instant ? une fois encore
		select {
		case <-ctx.Done():
			return Point{Texte: pasDeReponse}
		case <-time.After(s.repos()):
		}
		politique, err = s.politiqueSTS(ctx, d)
	}
	if err != nil {
		p.Texte = "le fichier mta-sts.txt ne se lit pas : la protection est ignorée"
		return p
	}
	p.Detail = couper(p.Detail+" · "+strings.Join(strings.Fields(strings.ReplaceAll(politique, "\n", " ; ")), " "), 300)
	mode, version, duree, permis := "", "", "", []string{}
	z := bufio.NewScanner(strings.NewReader(politique))
	for z.Scan() {
		k, v, _ := strings.Cut(z.Text(), ":")
		switch v = strings.ToLower(strings.TrimSpace(v)); strings.TrimSpace(k) {
		case "version":
			version = v
		case "max_age":
			duree = v
		case "mode":
			mode = v
		case "mx":
			permis = append(permis, v)
		}
	}
	if _, err := strconv.ParseUint(duree, 10, 32); err != nil || version != "stsv1" || !slices.Contains([]string{"enforce", "testing", "none"}, mode) {
		p.Texte = "fichier mta-sts.txt mal écrit : la protection est ignorée"
		return p
	}
	if mode == "none" { // sans liste de serveurs, c'est permis
		p.Etat, p.Texte = Inconnu, "coupé (« none »)"
		return p
	}
	for _, m := range mx {
		if !slices.ContainsFunc(permis, func(x string) bool { return couvre(x, m) }) {
			if p.Texte = "un de vos serveurs n'est pas dans la liste du fichier mta-sts.txt"; mode == "enforce" {
				p.Etat, p.Texte = Erreur, p.Texte+" : des mails sont perdus"
			}
			p.Detail = couper(m+" · "+p.Detail, 300)
			return p
		}
	}
	if p.Etat, p.Texte = OK, "chiffrement obligatoire"; mode == "testing" {
		p.Texte = "en essai (« testing ») : rien n'est encore refusé"
	}
	return p
}

// errSTS : le site a répondu, mais pas le fichier.
var errSTS = errors.New("réponse inattendue")

func (s *Suivi) repos() time.Duration {
	if s.HTTP != nil { // essais
		return time.Millisecond
	}
	return 5 * time.Second
}

// couvre : « *.example.org » vaut pour un seul niveau (RFC 8461 § 4.1).
func couvre(motif, nom string) bool {
	if suite, ok := strings.CutPrefix(motif, "*."); ok {
		_, reste, _ := strings.Cut(nom, ".")
		return reste == suite
	}
	return motif == nom
}

func (s *Suivi) politiqueSTS(ctx context.Context, d string) (string, error) {
	h := s.HTTP
	if h == nil { // jamais une adresse interne, ni une redirection (interdite par la norme)
		n := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (MTA-STS)")}
		h = &http.Client{Timeout: delaiDNS, Transport: &http.Transport{Proxy: nil, DialContext: n.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 10 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://mta-sts."+d+"/.well-known/mta-sts.txt", nil)
	if err != nil {
		return "", err
	}
	q.Header.Set("User-Agent", "mirador-server")
	r, err := h.Do(q)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err == nil && r.StatusCode != http.StatusOK {
		err = errSTS
	}
	return strings.ToValidUTF8(string(b), "?"), err
}

func (s *Suivi) tlsRPT(ctx context.Context, d string) Point {
	brut, err := s.txt(ctx, "_smtp._tls."+d)
	if err != nil {
		return Point{Texte: pasDeReponse}
	}
	l := debute(brut, "v=TLSRPTv1")
	if len(l) == 0 {
		return facultatif
	}
	p := Point{Etat: OK, Texte: "rapports demandés", Detail: couper(l[0], 300), valeur: l[0]}
	if len(l) > 1 || !strings.Contains(strings.ToLower(l[0]), "rua=") {
		p.Etat, p.Texte = Attention, "mal écrit : aucun rapport ne viendra"
	}
	return p
}

func (s *Suivi) dnssec(ctx context.Context, d string) Point {
	if s.Question == nil {
		return Point{}
	}
	signe, err := s.signe(ctx, d)
	switch {
	case err != nil:
		return Point{Texte: pasDeReponse}
	case signe:
		return Point{Etat: OK, Texte: "domaine signé"}
	}
	return facultatif
}

func (s *Suivi) signe(ctx context.Context, d string) (bool, error) {
	if p, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil {
		d = p
	}
	l, err := s.Question(ctx, d, typeDS)
	return len(l) > 0, err
}

// dane : empreinte du certificat de chaque serveur, publiée dans un domaine
// signé.
func (s *Suivi) dane(ctx context.Context, mx []string) Point {
	if s.Question == nil {
		return Point{}
	}
	var avec, sans []string
	mauvais := false
	for _, m := range mx[:min(len(mx), 10)] {
		l, err := s.Question(ctx, "_25._tcp."+m, typeTLSA)
		if err != nil {
			return Point{Texte: pasDeReponse}
		}
		if len(l) == 0 {
			sans = append(sans, m)
			continue
		}
		avec = append(avec, m)
		// Pour le mail, seuls les usages 2 et 3 comptent (RFC 7672 § 3.1.3).
		mauvais = mauvais || !slices.ContainsFunc(l, func(b []byte) bool { return len(b) > 3 && (b[0] == 2 || b[0] == 3) })
	}
	if len(avec) == 0 {
		return facultatif
	}
	p := Point{Etat: OK, Texte: "certificat annoncé dans le DNS", Detail: couper(strings.Join(avec, ", "), 300)}
	if len(sans) > 0 {
		p.Etat, p.Texte, p.Detail = Attention, "absent pour une partie de vos serveurs", couper(strings.Join(sans, ", "), 300)
		return p
	}
	if mauvais {
		p.Etat, p.Texte = Attention, "écrit d'une façon que les serveurs de mail ignorent (usage 0 ou 1)"
		return p
	}
	for _, m := range avec {
		switch ok, err := s.signe(ctx, m); {
		case err != nil:
			return Point{Texte: pasDeReponse}
		case !ok:
			p.Etat, p.Texte = Attention, "ignoré : le domaine du serveur n'est pas signé (DNSSEC)"
			return p
		}
	}
	return p
}

// --- Changements -------------------------------------------------------------

// Changement d'un enregistrement entre deux passages.
type Changement struct {
	Le    int64  `json:"le"`
	Quoi  string `json:"quoi"`
	Avant string `json:"avant,omitempty"`
	Apres string `json:"apres,omitempty"`
	// Hotes : noms concernés, pour un changement d'adresse (SPEC § 470).
	Hotes []string `json:"hotes,omitempty"`
}

const (
	gardeChangements = 30 * 24 * time.Hour
	maxChangements   = 10
)

// releve : une valeur du DNS ; muet : pas de réponse cette fois.
type releve struct {
	quoi, valeur string
	muet         bool
}

// comparer note ce qui a changé depuis le dernier passage. Une question restée
// sans réponse ne compte pas.
func (d Domaine) comparer(avant Domaine, autres []releve, t time.Time) Domaine {
	d.Releve = map[string]string{}
	for _, c := range avant.Changements {
		if t.Sub(time.Unix(c.Le, 0)) < gardeChangements {
			d.Changements = append(d.Changements, c)
		}
	}
	for _, x := range append([]releve{{"SPF", d.SPF.valeur, d.SPF.muet()}, {"DKIM", d.DKIM.valeur, d.DKIM.muet()}, {"DMARC", d.DMARC.valeur, d.DMARC.muet()},
		{"MTA-STS", d.MTASTS.valeur, d.MTASTS.muet()}, {"CAA", d.CAA.valeur, d.CAA.muet()}}, autres...) {
		vieux, vu := avant.Releve[x.quoi]
		if x.muet {
			if vu {
				d.Releve[x.quoi] = vieux
			}
			continue
		}
		neuf := resume(x.valeur)
		if d.Releve[x.quoi] = neuf; vu && neuf != vieux {
			d.Changements = append(d.Changements, Changement{Le: t.Unix(), Quoi: x.quoi, Avant: vieux, Apres: neuf})
		}
	}
	d.Changements = borner(d.Changements)
	return d
}

func (p Point) muet() bool { return p.Texte == pasDeReponse || p.Texte == "" }

// resume : valeur entière si elle est courte ; sinon le début et une
// empreinte, qui suffit pour voir un changement.
func resume(s string) string {
	if len(s) <= 300 {
		return s
	}
	h := sha256.Sum256([]byte(s))
	return couper(s, 200) + " (" + hex.EncodeToString(h[:4]) + ")"
}

// --- Questions directes au DNS -------------------------------------------------

// QuestionSysteme : demande aux serveurs DNS du système (/etc/resolv.conf), en
// UDP puis en TCP si la réponse est trop longue.
func QuestionSysteme(ctx context.Context, nom string, genre dnsmessage.Type) ([][]byte, error) {
	ctx, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	err := errors.New("aucun serveur DNS")
	for _, srv := range serveursDNS("/etc/resolv.conf", "/run/systemd/resolve/resolv.conf") {
		var l [][]byte
		if l, err = demander(ctx, &net.Dialer{}, srv, nom, genre, true); err == nil {
			return l, nil
		}
	}
	if genre != typeDS {
		return nil, err
	}
	// Dans un conteneur Docker, tout passe par le systemd-resolved de la
	// machine et son fichier n'est pas visible. La réponse est chez le registre.
	d := &net.Dialer{Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (DNSSEC)")}
	return auRegistre(ctx, net.DefaultResolver, d, "53", nom)
}

// auRegistre : l'enregistrement DS est écrit dans la zone du dessus (« fr »
// pour « example.fr »). On le demande à ses serveurs, trois au plus.
func auRegistre(ctx context.Context, r interface {
	LookupNS(ctx context.Context, nom string) ([]*net.NS, error)
}, d *net.Dialer, port, nom string) ([][]byte, error) {
	_, zone, ok := strings.Cut(strings.TrimSuffix(nom, "."), ".")
	if !ok || zone == "" {
		return nil, errors.New("pas de zone au-dessus de ce nom")
	}
	serveurs, err := r.LookupNS(ctx, zone+".")
	if err != nil {
		return nil, err
	}
	err = errors.New("aucun serveur DNS pour cette extension")
	for _, x := range serveurs[:min(len(serveurs), 3)] {
		var l [][]byte
		if l, err = demander(ctx, d, net.JoinHostPort(strings.TrimSuffix(x.Host, "."), port), nom, typeDS, false); err == nil {
			return l, nil
		}
	}
	return nil, err
}

// serveursDNS : ceux du système, puis ceux que systemd-resolved utilise
// lui-même. Réglé sur « DNSSEC=no » (Ubuntu, Debian), il refuse les questions
// DNSSEC sans les transmettre : il faut les poser derrière lui (SPEC § 413).
func serveursDNS(fichiers ...string) (l []string) {
	for _, f := range fichiers {
		b, _ := os.ReadFile(f) // #nosec G304 -- deux chemins écrits dans le code
		n := 0
		for _, x := range strings.Split(string(b), "\n") {
			if f := strings.Fields(x); len(f) > 1 && f[0] == "nameserver" && n < 3 {
				n++
				if srv := net.JoinHostPort(f[1], "53"); !slices.Contains(l, srv) {
					l = append(l, srv)
				}
			}
		}
	}
	return l
}

// demander : recursif, le serveur cherche la réponse pour nous ; sinon il doit
// la connaître lui-même (il fait autorité).
func demander(ctx context.Context, d *net.Dialer, srv, nom string, genre dnsmessage.Type, recursif bool) (l [][]byte, err error) {
	err = poser(ctx, d, srv, nom, genre, recursif, func(b []byte, id [2]byte, n dnsmessage.Name) (coupe bool, err error) {
		l, coupe, err = lireReponse(b, id, n, genre)
		return coupe, err
	})
	return l, err
}

// poser la question en UDP, puis en TCP si la réponse est trop longue. lire
// dit si elle est coupée.
func poser(ctx context.Context, d *net.Dialer, srv, nom string, genre dnsmessage.Type, recursif bool, lire func(b []byte, id [2]byte, n dnsmessage.Name) (coupe bool, err error)) error {
	n, err := dnsmessage.NewName(strings.TrimSuffix(nom, ".") + ".")
	if err != nil {
		return err
	}
	var id [2]byte
	_, _ = rand.Read(id[:])
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(id[:]), RecursionDesired: recursif},
		Questions: []dnsmessage.Question{{Name: n, Type: genre, Class: dnsmessage.ClassINET}}}
	paquet, err := q.Pack()
	if err != nil {
		return err
	}
	for _, reseau := range []string{"udp", "tcp"} {
		b, err := echanger(ctx, d, reseau, srv, paquet)
		if err != nil {
			return err
		}
		coupe, err := lire(b, id, n)
		if err == nil && !recursif && b[2]&4 == 0 {
			return errors.New("ce serveur DNS ne connaît pas la zone")
		}
		if err != nil || !coupe {
			return err
		}
	}
	return errors.New("réponse DNS coupée")
}

func echanger(ctx context.Context, d *net.Dialer, reseau, srv string, paquet []byte) ([]byte, error) {
	n := *d
	n.Timeout = 5 * time.Second
	c, err := n.DialContext(ctx, reseau, srv)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	fin := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(fin) {
		fin = d
	}
	_ = c.SetDeadline(fin)
	if reseau == "udp" {
		if _, err := c.Write(paquet); err != nil {
			return nil, err
		}
		b := make([]byte, 4096)
		n, err := c.Read(b)
		return b[:n], err
	}
	taille := binary.BigEndian.AppendUint16(nil, uint16(len(paquet))) // #nosec G115 -- une question tient en 512 octets
	if _, err := c.Write(append(taille, paquet...)); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(c, taille); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(taille))
	_, err = io.ReadFull(c, b)
	return b, err
}

var errReponse = errors.New("réponse DNS illisible")

// ouvrirReponse : c'est bien la réponse à notre question. Coupée : rien
// d'autre n'est regardé.
func ouvrirReponse(p *dnsmessage.Parser, b []byte, id [2]byte, nom dnsmessage.Name, genre dnsmessage.Type) (dnsmessage.Header, error) {
	h, err := p.Start(b)
	if err != nil || !bytes.Equal(b[:2], id[:]) || !h.Response {
		return dnsmessage.Header{}, errReponse
	}
	if h.Truncated {
		return h, nil
	}
	if h.RCode != dnsmessage.RCodeSuccess && h.RCode != dnsmessage.RCodeNameError {
		return h, errors.New("le DNS refuse de répondre")
	}
	q, err := p.AllQuestions()
	if err != nil || len(q) != 1 || q[0].Type != genre || !strings.EqualFold(q[0].Name.String(), nom.String()) {
		return h, errors.New("réponse DNS à une autre question")
	}
	return h, nil
}

// lireReponse : contenu des enregistrements du genre demandé (alias suivis par
// le serveur DNS).
func lireReponse(b []byte, id [2]byte, nom dnsmessage.Name, genre dnsmessage.Type) (l [][]byte, coupe bool, err error) {
	var p dnsmessage.Parser
	h, err := ouvrirReponse(&p, b, id, nom, genre)
	if err != nil || h.Truncated || h.RCode == dnsmessage.RCodeNameError {
		return nil, h.Truncated, err
	}
	for {
		r, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return l, false, nil
		}
		if err != nil {
			return nil, false, errReponse
		}
		if r.Type != genre {
			if err := p.SkipAnswer(); err != nil {
				return nil, false, errReponse
			}
			continue
		}
		x, err := p.UnknownResource()
		if err != nil {
			return nil, false, errReponse
		}
		l = append(l, x.Data)
	}
}
