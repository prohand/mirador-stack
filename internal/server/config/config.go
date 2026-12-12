// SPDX-License-Identifier: GPL-3.0-or-later

// Package config : fichier de démarrage de mirador-server.
//
// Règle du brief : ce fichier ne contient QUE ce qui est nécessaire au
// démarrage. Tout le reste (machines, alertes, rétention, notifications…) se
// règle dans l'interface et vit dans la base.
//
//	MIRADOR_ECOUTE_AGENTS      adresse d'écoute des agents     (ex. 0.0.0.0:9440)
//	MIRADOR_ECOUTE_INTERFACE   adresse d'écoute de l'interface (ex. 0.0.0.0:9441)
//	MIRADOR_TLS_CERTIFICAT     certificat TLS (facultatif : nginx fait le TLS)
//	MIRADOR_TLS_CLE            clé TLS (avec le certificat)
//	MIRADOR_TLS_AUTO           noms de domaine : certificat obtenu et renouvelé
//	                           seul (ACME, Let's Encrypt par défaut ; SPEC § 167)
//	MIRADOR_TLS_AUTO_EMAIL     adresse de contact du compte ACME (facultatif)
//	MIRADOR_TLS_AUTO_ACME      annuaire ACME (facultatif : autorité interne)
//	MIRADOR_TLS_12             « oui » : accepte aussi TLS 1.2 (anciens Windows ;
//	                           défaut : TLS 1.3 seul ; SPEC § 168)
//	MIRADOR_DONNEES            dossier des données (base, métriques, logs, sauvegardes)
//	MIRADOR_FICHIER_CLE        fichier de la clé de chiffrement des secrets (32 octets, base64)
//	MIRADOR_PROXY              adresses de nginx, seules autorisées à donner
//	                           l'IP du client (X-Forwarded-For) — voir SPEC § 5
package config

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// Serveur : réglages de démarrage.
type Serveur struct {
	EcouteAgents    string
	EcouteInterface string
	TLSCertificat   string
	TLSCle          string
	// TLS automatique (SPEC § 167) : noms de domaine servis, contact et
	// annuaire ACME (vide : Let's Encrypt). Exclut le certificat en fichier.
	TLSAuto         []string
	TLSAutoEmail    string
	TLSAutoAnnuaire string
	// TLS12 : TLS 1.2 accepté en plus de 1.3 (suites ECDHE + AEAD seulement),
	// pour PowerShell sous Windows Server 2016/2019 et Windows 10 (SPEC § 168).
	TLS12      bool
	Donnees    string
	FichierCle string
	Proxys     []netip.Prefix
	// AgentsEnDirect : MIRADOR_AGENTS_SEULEMENT_PROXY=non. L'écoute des
	// agents répond aussi aux connexions qui ne viennent pas du proxy
	// (défaut : non, même filtre que l'interface, SPEC § 181 (revue du 10/12)).
	AgentsEnDirect bool
	// Mise à jour du serveur depuis l'interface (SPEC § 102) : dossiers
	// d'échange avec mirador-maj-serveur (VPS). Vide : désactivée. Dossier
	// absent : l'interface explique comment installer le service.
	MajDemande, MajEtat string
	// Fichier : chemin du fichier de démarrage lu (pas une clé ; copié dans
	// les sauvegardes pour mémoire, il ne contient aucun secret).
	Fichier string
}

// Defaut : valeurs par défaut (conteneur Docker, nginx devant).
func Defaut() Serveur {
	return Serveur{
		EcouteAgents:    "0.0.0.0:9440",
		EcouteInterface: "0.0.0.0:9441",
		Donnees:         "/var/lib/mirador",
		FichierCle:      "/run/secrets/mirador_cle",
		MajDemande:      "/var/lib/mirador-maj",
		MajEtat:         "/var/lib/mirador-maj-etat",
	}
}

// Lire analyse le fichier CLE=valeur (même format que l'agent).
func Lire(r io.Reader) (Serveur, error) {
	s := Defaut()
	vues := map[string]bool{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		ligne := strings.TrimSpace(sc.Text())
		if ligne == "" || strings.HasPrefix(ligne, "#") {
			continue
		}
		cle, val, ok := strings.Cut(ligne, "=")
		if !ok {
			return Serveur{}, fmt.Errorf("ligne %d : « CLE=valeur » attendu", n)
		}
		cle, val = strings.TrimSpace(cle), strings.Trim(strings.TrimSpace(val), `"'`)
		if vues[cle] {
			return Serveur{}, fmt.Errorf("ligne %d : %s en double", n, cle)
		}
		vues[cle] = true
		switch cle {
		case "MIRADOR_ECOUTE_AGENTS":
			s.EcouteAgents = val
		case "MIRADOR_ECOUTE_INTERFACE":
			s.EcouteInterface = val
		case "MIRADOR_TLS_CERTIFICAT":
			s.TLSCertificat = val
		case "MIRADOR_TLS_CLE":
			s.TLSCle = val
		case "MIRADOR_TLS_AUTO":
			for _, d := range strings.Split(val, ",") {
				if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
					s.TLSAuto = append(s.TLSAuto, d)
				}
			}
		case "MIRADOR_TLS_AUTO_EMAIL":
			s.TLSAutoEmail = val
		case "MIRADOR_TLS_AUTO_ACME":
			s.TLSAutoAnnuaire = val
		case "MIRADOR_TLS_12":
			switch val {
			case "oui":
				s.TLS12 = true
			case "non", "":
			default:
				return Serveur{}, fmt.Errorf("ligne %d : MIRADOR_TLS_12 : « oui » ou « non », pas %q", n, val)
			}
		case "MIRADOR_AGENTS_SEULEMENT_PROXY":
			switch val {
			case "oui", "":
				s.AgentsEnDirect = false
			case "non":
				s.AgentsEnDirect = true
			default:
				return Serveur{}, fmt.Errorf("ligne %d : MIRADOR_AGENTS_SEULEMENT_PROXY : « oui » ou « non », pas %q", n, val)
			}
		case "MIRADOR_DONNEES":
			s.Donnees = val
		case "MIRADOR_FICHIER_CLE":
			s.FichierCle = val
		case "MIRADOR_MAJ_DEMANDE", "MIRADOR_MAJ_ETAT":
			if val == "non" {
				val = ""
			}
			if cle == "MIRADOR_MAJ_DEMANDE" {
				s.MajDemande = val
			} else {
				s.MajEtat = val
			}
		case "MIRADOR_PROXY":
			for _, p := range strings.Split(val, ",") {
				if p = strings.TrimSpace(p); p == "" {
					continue
				}
				pref, err := prefixe(p)
				if err != nil {
					return Serveur{}, fmt.Errorf("ligne %d : MIRADOR_PROXY : %w", n, err)
				}
				s.Proxys = append(s.Proxys, pref)
			}
		default:
			return Serveur{}, fmt.Errorf("ligne %d : clé inconnue %q (le reste se règle dans l'interface)", n, cle)
		}
	}
	if err := sc.Err(); err != nil {
		return Serveur{}, err
	}
	return s, s.Valider()
}

// prefixe accepte une adresse (10.0.0.1) ou un réseau (172.30.0.0/24).
func prefixe(p string) (netip.Prefix, error) {
	if strings.Contains(p, "/") {
		return netip.ParsePrefix(p)
	}
	a, err := netip.ParseAddr(p)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Valider vérifie les réglages.
func (s *Serveur) Valider() error {
	var errs []error
	for nom, adr := range map[string]string{"MIRADOR_ECOUTE_AGENTS": s.EcouteAgents, "MIRADOR_ECOUTE_INTERFACE": s.EcouteInterface} {
		if _, _, err := net.SplitHostPort(adr); err != nil {
			errs = append(errs, fmt.Errorf("%s invalide %q", nom, adr))
		}
	}
	if s.EcouteAgents == s.EcouteInterface {
		errs = append(errs, errors.New("agents et interface doivent écouter sur deux adresses différentes (SPEC § 5)"))
	}
	// Écoute ouverte au réseau : il faut nginx devant (MIRADOR_PROXY) ou le
	// TLS fait ici. Sinon l'interface serait servie en clair, et toutes les
	// connexions sembleraient venir de la même adresse (verrous communs).
	if len(s.Proxys) == 0 && !s.TLSActif() {
		for nom, adr := range map[string]string{"MIRADOR_ECOUTE_AGENTS": s.EcouteAgents, "MIRADOR_ECOUTE_INTERFACE": s.EcouteInterface} {
			if !ecouteLocale(adr) {
				errs = append(errs, fmt.Errorf("%s=%s écoute hors de la machine : régler MIRADOR_PROXY (adresse de nginx) ou le TLS, ou écouter sur 127.0.0.1", nom, adr))
			}
		}
	}
	if (s.TLSCertificat == "") != (s.TLSCle == "") {
		errs = append(errs, errors.New("MIRADOR_TLS_CERTIFICAT et MIRADOR_TLS_CLE vont ensemble"))
	}
	errs = append(errs, s.validerTLSAuto()...)
	if s.TLS12 && !s.TLSActif() {
		errs = append(errs, errors.New("MIRADOR_TLS_12 demande le TLS fait par mirador (MIRADOR_TLS_AUTO ou MIRADOR_TLS_CERTIFICAT) ; derrière un proxy, c'est le proxy qui choisit les versions"))
	}
	if !strings.HasPrefix(s.Donnees, "/") {
		errs = append(errs, errors.New("MIRADOR_DONNEES doit être un chemin absolu"))
	}
	if !strings.HasPrefix(s.FichierCle, "/") {
		errs = append(errs, errors.New("MIRADOR_FICHIER_CLE doit être un chemin absolu"))
	}
	for nom, ch := range map[string]string{"MIRADOR_MAJ_DEMANDE": s.MajDemande, "MIRADOR_MAJ_ETAT": s.MajEtat} {
		if ch != "" && !strings.HasPrefix(ch, "/") {
			errs = append(errs, fmt.Errorf("%s doit être un chemin absolu (ou « non »)", nom))
		}
	}
	return errors.Join(errs...)
}

// TLSActif : le TLS est fait par mirador-server (fichiers ou automatique).
func (s *Serveur) TLSActif() bool {
	return s.TLSCertificat != "" || len(s.TLSAuto) > 0
}

// maxDomainesTLS : au-delà, il s'agit d'une erreur de saisie (et chaque nom
// coûte une demande à l'autorité de certification).
const maxDomainesTLS = 10

// validerTLSAuto vérifie les réglages du TLS automatique.
func (s *Serveur) validerTLSAuto() []error {
	var errs []error
	if len(s.TLSAuto) == 0 {
		if s.TLSAutoEmail != "" || s.TLSAutoAnnuaire != "" {
			errs = append(errs, errors.New("MIRADOR_TLS_AUTO_EMAIL et MIRADOR_TLS_AUTO_ACME demandent MIRADOR_TLS_AUTO"))
		}
		return errs
	}
	if s.TLSCertificat != "" {
		errs = append(errs, errors.New("MIRADOR_TLS_AUTO ou MIRADOR_TLS_CERTIFICAT : l'un ou l'autre"))
	}
	if len(s.TLSAuto) > maxDomainesTLS {
		errs = append(errs, fmt.Errorf("MIRADOR_TLS_AUTO : %d noms au plus", maxDomainesTLS))
	}
	for _, d := range s.TLSAuto {
		if !NomDomaineValide(d) {
			errs = append(errs, fmt.Errorf("MIRADOR_TLS_AUTO : %q n'est pas un nom de domaine (ni adresse IP, ni « * »)", d))
		}
	}
	if e := s.TLSAutoEmail; e != "" {
		local, dom, ok := strings.Cut(e, "@")
		if !ok || local == "" || !NomDomaineValide(dom) || len(e) > 254 || strings.ContainsAny(e, " \t<>,;\"") {
			errs = append(errs, fmt.Errorf("MIRADOR_TLS_AUTO_EMAIL invalide %q", e))
		}
	}
	if a := s.TLSAutoAnnuaire; a != "" {
		u, err := url.Parse(a)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			errs = append(errs, fmt.Errorf("MIRADOR_TLS_AUTO_ACME : adresse https://… attendue (%q)", a))
		}
	}
	return errs
}

// NomDomaineValide : nom DNS complet (au moins un point), sans joker ni
// adresse IP : seuls ces noms peuvent recevoir un certificat ACME.
func NomDomaineValide(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return false
	}
	for _, morceau := range strings.Split(d, ".") {
		if len(morceau) == 0 || len(morceau) > 63 || morceau[0] == '-' || morceau[len(morceau)-1] == '-' {
			return false
		}
		for _, c := range morceau {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// ecouteLocale : l'adresse n'est joignable que depuis la machine elle-même
// (127.0.0.1, ::1, localhost).
func ecouteLocale(adr string) bool {
	hote, _, err := net.SplitHostPort(adr)
	if err != nil {
		return true // adresse invalide : déjà signalée
	}
	if hote == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(hote)
	return err == nil && ip.IsLoopback()
}

// LireCle charge la clé de chiffrement des secrets (32 octets en base64).
// Refusée si le fichier est lisible par tous.
func LireCle(chemin string) ([]byte, error) {
	info, err := os.Stat(chemin)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o004 != 0 {
		return nil, fmt.Errorf("%s est lisible par tous : chmod 0400", chemin)
	}
	brut, err := os.ReadFile(chemin) // #nosec G304 -- chemin du fichier de démarrage
	if err != nil {
		return nil, err
	}
	cle, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(brut)))
	if err != nil || len(cle) != 32 {
		return nil, fmt.Errorf("%s : 32 octets en base64 attendus (openssl rand -base64 32)", chemin)
	}
	return cle, nil
}

// Taille du parc (SPEC § 141) : calculée par le serveur d'après les
// machines approuvées (avec une marge), ou prévue dans l'interface
// (Réglages › Conservation des données). Rien à régler dans ce fichier.
const (
	TailleParcDefaut = 50
	TailleParcMax    = 5000
)

// Dimensions : plafonds tirés de la taille du parc. Pour un petit parc
// (une trentaine de machines), ce sont les valeurs mesurées depuis le début ;
// au-delà, ils grandissent avec le parc.
type Dimensions struct {
	Machines        int
	Series          int     // séries actives au plus, toutes machines (~1 000 par agent)
	Memoire         int64   // plafond souple du ramasse-miettes (GOMEMLIMIT), octets
	Places          int     // requêtes qui décodent un lot (métriques, logs) en même temps
	Legeres         int     // petites requêtes (config, battement, maj, direct) en même temps
	Telechargements int     // binaires d'agent servis en même temps (vagues de mise à jour)
	RequetesIP      float64 // requêtes par seconde depuis une même adresse (site derrière un NAT)
}

// MemoireParSonde : mémoire d'une sonde de services sur le serveur (~5
// séries actives à ~3,3 Ko, plus son état), retour du 12/12 (jusqu'à
// 1 000 sondes : ~24 Mio).
const MemoireParSonde = 24 << 10

// AvecSondes : plafond mémoire augmenté pour n sondes.
func (d Dimensions) AvecSondes(n int) Dimensions {
	d.Memoire += int64(max(n, 0)) * MemoireParSonde
	return d
}

// DimensionsPour : plafonds pour n machines prévues.
func DimensionsPour(n int) Dimensions {
	if n < 1 {
		n = TailleParcDefaut
	}
	// Mémoire (PROGRES § 16.1) : ~3,3 Ko par série active + le reste du
	// serveur, soit ~3,5 Mio par machine plus 80 Mio de base ; jamais moins
	// que 230 Mio (200 jusqu'au 30/11 : mesure du VPS, ramasse-miettes trop
	// fréquent, SPEC § 145). Séries : ~1 000 par agent, 20 % de marge.
	return Dimensions{Machines: n, Series: max(40_000, n*1_200), Memoire: max(230<<20, 80<<20+int64(n)*(7<<20)/2),
		Places: max(4, n/50), Legeres: max(16, n/10), Telechargements: max(2, n/300), RequetesIP: max(50, float64(n)*0.4)}
}
