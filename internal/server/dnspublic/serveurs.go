// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/smtp"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/gardien"
)

// Vos serveurs de messagerie, vus d'Internet (SPEC § 475) :
//   - le nom inverse de leurs adresses. Sans lui, Gmail et d'autres refusent
//     leurs mails ;
//   - le certificat de chaque port. Un programme qui n'a pas été relancé sert
//     encore l'ancien, même si le site web a le nouveau.

const (
	maxServeurs  = 10
	delaiPort    = 15 * time.Second // le port 25 fait parfois attendre exprès
	bientotFinie = 14 * 24 * time.Hour

	// MetriqueInverse : adresse sans nom inverse correct ; MetriqueCertificat :
	// jours restants d'un certificat à remplacer.
	MetriqueInverse    = "mirador_mail_nom_inverse"
	MetriqueCertificat = "mirador_mail_certificat_bientot"
)

// PortsMail : TLS dès la connexion, sauf le 25 et le 587 (STARTTLS).
var PortsMail = []string{"25", "465", "587", "993"}

// ServeurMail : un serveur, ses adresses publiques et ses ports.
type ServeurMail struct {
	// Regle : son adresse est écrite dans Messagerie ; sinon trouvé par le DNS
	// de vos domaines (MX).
	Regle    bool                  `json:"regle,omitempty"`
	Interne  bool                  `json:"interne,omitempty"` // le DNS d'ici ne donne qu'une adresse privée
	Adresses map[string]Point      `json:"adresses,omitempty"`
	Ports    map[string]Certificat `json:"ports,omitempty"`
}

// Certificat servi par un port. Fin à 0 : pas lu.
type Certificat struct {
	Point
	Debut int64 `json:"debut,omitempty"`
	Fin   int64 `json:"fin,omitempty"`
}

// Bientot : à remplacer. Deux semaines avant la fin ; moins pour un certificat
// de quelques jours, renouvelé plus tard.
func (c Certificat) Bientot(t time.Time) bool {
	if c.Fin == 0 {
		return false
	}
	reste := time.Unix(c.Fin, 0).Sub(t)
	return reste < min(bientotFinie, time.Duration(c.Fin-c.Debut)*time.Second/4)
}

// Jours restants ; 0 : dernier jour, ou expiré.
func (c Certificat) Jours(t time.Time) int {
	return max(0, int(time.Unix(c.Fin, 0).Sub(t).Hours()/24))
}

// Vue : l'état du jour. La date de fin approche entre deux lectures.
func (c Certificat) Vue(t time.Time) Point {
	switch {
	case c.Fin == 0:
		return c.Point
	case t.Unix() >= c.Fin:
		return Point{Etat: Erreur, Texte: "expiré : les connexions sont refusées", Detail: c.Detail}
	case c.Etat == OK && c.Bientot(t):
		return Point{Etat: Attention, Texte: "expire bientôt : à renouveler, puis relancer le service", Detail: c.Detail}
	}
	return c.Point
}

const (
	portMuet    = "pas de réponse depuis Mirador"
	sansInverse = "aucun nom : des mails seront refusés"
)

// Inverse : noms donnés à une adresse (PTR).
type Inverse func(ctx context.Context, adresse string) ([]string, error)

// Port ouvre une connexion vers un serveur de messagerie.
type Port func(ctx context.Context, hote, port string) (net.Conn, error)

// PortSysteme : jamais une adresse interne.
func PortSysteme(ctx context.Context, hote, port string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (ports mail)")}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(hote, port))
}

// serveursMail : ceux de regles, et ceux que vos domaines annoncent s'ils sont
// à vous (même adresse qu'un des premiers, ou adresse publique déclarée). Le
// relais d'un tiers n'est pas interrogé.
func (s *Suivi) serveursMail(ctx context.Context, regles, annonces, siennes []string, avant map[string]ServeurMail, t time.Time) (out map[string]ServeurMail, muet bool) {
	if len(regles) == 0 {
		return nil, false
	}
	vous := map[string]bool{}
	for _, a := range siennes {
		vous[a] = true
	}
	out = map[string]ServeurMail{}
	lus := map[string]Hote{}
	for _, nom := range regles {
		h, _, silence := s.lireHote(ctx, nom, t)
		if muet = muet || silence; silence {
			x := avant[nom]
			x.Regle = true
			out[nom] = x
			continue
		}
		out[nom], lus[nom] = ServeurMail{Regle: true, Interne: h.Interne}, h
		for _, a := range h.Adresses {
			vous[a] = true
		}
	}
	for _, nom := range annonces {
		if _, vu := out[nom]; vu || len(out) >= maxServeurs {
			continue
		}
		h, _, silence := s.lireHote(ctx, nom, t)
		if silence {
			muet = true
			if x, connu := avant[nom]; connu {
				out[nom] = x
			}
			continue
		}
		if slices.ContainsFunc(h.Adresses, func(a string) bool { return vous[a] }) {
			out[nom], lus[nom] = ServeurMail{}, h
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for nom, h := range lus {
		wg.Go(func() {
			defer gardien.Rattraper("DNS public")
			x, silence := s.serveurMail(ctx, nom, h, avant[nom], t)
			mu.Lock()
			defer mu.Unlock()
			x.Regle, x.Interne = out[nom].Regle, h.Interne
			if s.Port != nil && !slices.Contains(annonces, nom) {
				x.sansProxy()
			}
			out[nom], muet = x, muet || silence
		})
	}
	wg.Wait()
	return out, muet
}

// sansProxy : aucun port de messagerie ne répond et aucun domaine n'annonce ce
// nom. C'est sans doute l'adresse d'un proxy web (Cloudflare, Pangolin), pas
// celle qui envoie les mails : son nom inverse n'est pas à corriger.
func (x ServeurMail) sansProxy() {
	for _, c := range x.Ports {
		if c.Vu > 0 {
			return
		}
	}
	for a, p := range x.Adresses {
		if p.Etat == Erreur || p.Etat == Attention {
			p.Etat, p.Texte = Inconnu, "pas jugé : aucun port mail ne répond ici, sans doute un proxy web"
			x.Adresses[a] = p
		}
	}
}

func (s *Suivi) serveurMail(ctx context.Context, nom string, h Hote, avant ServeurMail, t time.Time) (x ServeurMail, muet bool) {
	if len(h.Adresses) == 0 {
		return x, false
	}
	if s.Inverse != nil {
		x.Adresses = map[string]Point{}
		for _, a := range h.Adresses {
			p := s.inverse(ctx, nom, a)
			if p.Texte == pasDeReponse {
				muet = true
				if v := avant.Adresses[a]; t.Sub(time.Unix(v.Vu, 0)) < gardeReponse {
					p = v
				}
			} else {
				p.Vu = t.Unix()
			}
			x.Adresses[a] = p
		}
	}
	if s.Port != nil {
		x.Ports = map[string]Certificat{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, port := range PortsMail {
			wg.Go(func() {
				defer gardien.Rattraper("DNS public")
				c := s.certificat(ctx, nom, port, t)
				// Muet aujourd'hui : la date de fin lue avant reste vraie une semaine.
				if v := avant.Ports[port]; c.Texte == portMuet && t.Sub(time.Unix(v.Vu, 0)) < gardeReponse {
					c = v
				}
				mu.Lock()
				defer mu.Unlock()
				x.Ports[port] = c
			})
		}
		wg.Wait()
	}
	return x, muet
}

// inverse : l'adresse doit avoir un nom, et ce nom revenir à l'adresse. C'est
// ce que vérifient les autres serveurs.
func (s *Suivi) inverse(ctx context.Context, nom, adresse string) Point {
	c, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	l, err := s.Inverse(c, adresse)
	if err != nil && !absent(err) && len(l) == 0 {
		return Point{Texte: pasDeReponse}
	}
	var noms []string
	for _, n := range l {
		if n = strings.ToLower(strings.TrimSuffix(n, ".")); n != "" && !slices.Contains(noms, n) {
			noms = append(noms, n)
		}
	}
	if len(noms) == 0 {
		return Point{Etat: Erreur, Texte: sansInverse}
	}
	detail := couper(strings.Join(noms, ", "), 300)
	if slices.Contains(noms, nom) { // lui revient déjà ici
		return Point{Etat: OK, Texte: "le bon nom", Detail: detail}
	}
	for _, n := range noms[:min(len(noms), 5)] {
		retour, err := s.DNS.LookupHost(c, n+".")
		if err != nil && !absent(err) {
			return Point{Texte: pasDeReponse}
		}
		if slices.ContainsFunc(retour, func(r string) bool { return memeAdresse(r, adresse) }) {
			return Point{Texte: "un autre nom, valable : à changer si des mails sont refusés", Detail: detail}
		}
	}
	return Point{Etat: Attention, Texte: "ce nom ne mène pas à cette adresse : des mails peuvent être refusés", Detail: detail}
}

func memeAdresse(a, b string) bool {
	x, err := netip.ParseAddr(a)
	y, err2 := netip.ParseAddr(b)
	return err == nil && err2 == nil && x.Unmap() == y.Unmap()
}

// certificat servi par un port. Rien n'est demandé au serveur : ni compte, ni
// mail.
func (s *Suivi) certificat(ctx context.Context, nom, port string, t time.Time) Certificat {
	muet := Certificat{Point: Point{Texte: portMuet}}
	ctx, fin := context.WithTimeout(ctx, delaiPort)
	defer fin()
	c, err := s.Port(ctx, nom, port)
	if err != nil {
		return muet
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	// #nosec G402 -- certificat lu même expiré ou fait maison, puis vérifié plus
	// bas ; rien de secret n'est envoyé.
	cfg := &tls.Config{ServerName: nom, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
	var etat tls.ConnectionState
	if port == "25" || port == "587" {
		m, err := smtp.NewClient(c, nom)
		if err != nil {
			return muet
		}
		if err := m.Hello("localhost"); err != nil { // coupé ou refusé : on ne sait rien
			return muet
		}
		if ok, _ := m.Extension("STARTTLS"); !ok {
			return Certificat{Point: Point{Etat: Attention, Texte: "ne propose pas de chiffrement", Vu: t.Unix()}}
		}
		if err := m.StartTLS(cfg); err != nil {
			return muet
		}
		etat, _ = m.TLSConnectionState()
		_ = m.Quit()
	} else {
		x := tls.Client(c, cfg)
		if err := x.HandshakeContext(ctx); err != nil {
			return muet
		}
		etat = x.ConnectionState()
		_, _ = io.WriteString(x, map[string]string{"465": "QUIT\r\n", "993": "a LOGOUT\r\n"}[port]) // poli
	}
	if len(etat.PeerCertificates) == 0 {
		return muet
	}
	return s.juger(nom, etat.PeerCertificates, t)
}

func (s *Suivi) juger(nom string, chaine []*x509.Certificate, t time.Time) Certificat {
	feuille := chaine[0]
	r := Certificat{Debut: feuille.NotBefore.Unix(), Fin: feuille.NotAfter.Unix(),
		Point: Point{Etat: OK, Texte: "valable", Vu: t.Unix(), Detail: couper(strings.Join(feuille.DNSNames, ", "), 300)}}
	milieu := x509.NewCertPool()
	for _, c := range chaine[1:min(len(chaine), 10)] {
		milieu.AddCert(c)
	}
	// La date est jugée à part, à chaque affichage.
	quand := t
	if t.After(feuille.NotAfter) {
		quand = feuille.NotAfter.Add(-time.Second)
	}
	_, err := feuille.Verify(x509.VerifyOptions{Roots: s.Racines, Intermediates: milieu, CurrentTime: quand})
	var invalide x509.CertificateInvalidError
	switch {
	case feuille.VerifyHostname(nom) != nil:
		r.Etat, r.Texte = Attention, "certificat d'un autre nom"
	case errors.As(err, &invalide) && invalide.Reason == x509.Expired:
		r.Etat, r.Texte = Attention, "certificat intermédiaire expiré, ou horloge fausse"
	case err != nil:
		r.Etat, r.Texte = Attention, "autorité pas reconnue (certificat fait maison ou incomplet)"
	}
	return r
}
