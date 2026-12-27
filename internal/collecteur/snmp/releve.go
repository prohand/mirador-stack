// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Source : lecture SNMP (réseau en vrai, données simulées dans les tests).
type Source interface {
	Get(oids []string) (*gosnmp.SnmpPacket, error)
	BulkWalkAll(racine string) ([]gosnmp.SnmpPDU, error)
}

// Bornes d'un relevé.
const (
	maxOIDParGet   = 30
	maxLignesTable = 2000 // lignes par colonne de table (protection mémoire)
	// maxReponsesReleve : réponses SNMP lues au plus pour tout un relevé.
	maxReponsesReleve = 20000
	maxTexte          = 128
)

// Releve lit les OID du préréglage et ajoute les métriques au lot.
func Releve(src Source, nomPrereglage string, b *metrics.Batch) error {
	if nomPrereglage == "onduleur" {
		return releveOnduleur(src, b)
	}
	p, ok := prereglages[nomPrereglage]
	if !ok {
		return fmt.Errorf("préréglage %q inconnu", nomPrereglage)
	}
	// Scalaires : GET par paquets de 30.
	trouves := 0
	for i := 0; i < len(p.scalaires); i += maxOIDParGet {
		lot := p.scalaires[i:min(i+maxOIDParGet, len(p.scalaires))]
		oids := make([]string, len(lot))
		parOID := map[string]scalaire{}
		for j, s := range lot {
			oids[j] = s.oid
			parOID[s.oid] = s
		}
		vars, err := lireScalaires(src, oids)
		if err != nil {
			return err
		}
		for _, pdu := range vars {
			s, ok := parOID[strings.TrimPrefix(pdu.Name, ".")]
			if !ok {
				continue
			}
			if emettre(b, s.nom, s.texte, pdu, nil) {
				trouves++
			}
		}
	}
	// Tables : colonne par colonne (relecture du 21/11 : l'entrée entière
	// était parcourue, toutes colonnes comprises, et gardée jusqu'à la fin
	// du relevé : ~5 fois trop de trafic, colonnes utiles tronquées sur un
	// grand switch, et jusqu'à ~30 Mio pour un équipement bogué). Budget de
	// réponses pour tout le relevé ; seules les colonnes d'étiquettes (une
	// par table, souvent partagée) restent en mémoire pendant le relevé.
	budget := maxReponsesReleve
	incompletes := 0
	marcher := func(racine string) []gosnmp.SnmpPDU {
		v, err := marcherBorne(src, racine, min(maxLignesTable, budget))
		budget -= len(v)
		if err != nil {
			incompletes++ // marche coupée en route (délai, équipement muet, budget)
		}
		return v
	}
	etiquettes := map[string]map[string]string{} // colonne d'étiquettes → index → valeur
	tables := p.tables
	if g := sessionDe(src); g != nil && g.Version == gosnmp.Version1 {
		// SNMP v1 ne transporte pas les compteurs 64 bits (ifHC*) : compteurs
		// 32 bits d'IF-MIB en plus, sous leur propre nom (ils repartent de
		// zéro après 4 Gio : débit faux au-delà de ~500 Mbit/s relevé à 60 s).
		tables = append(append([]table{}, tables...), tableOctets32)
	}
	for _, t := range tables {
		etiq, ok := etiquettes[t.colEtiq]
		if !ok {
			etiq = map[string]string{}
			for _, pdu := range marcher(t.colEtiq) {
				if idx, ok := strings.CutPrefix(strings.TrimPrefix(pdu.Name, "."), t.colEtiq+"."); ok {
					etiq[idx] = texte(pdu.Value)
				}
			}
			etiquettes[t.colEtiq] = etiq
		}
		for _, c := range t.colonnes {
			racine := t.entree + "." + c.sous
			for _, pdu := range marcher(racine) {
				idx, ok := strings.CutPrefix(strings.TrimPrefix(pdu.Name, "."), racine+".")
				if !ok {
					continue
				}
				valeurEtiq := etiq[idx]
				if valeurEtiq == "" {
					valeurEtiq = idx
				}
				labels := []metrics.Label{metrics.L(t.etiquette, valeurEtiq)}
				if t.garderIndex != "" {
					labels = append(labels, metrics.L(t.garderIndex, idx))
				}
				if emettre(b, c.nom, c.texte, pdu, labels) {
					trouves++
				}
			}
		}
	}
	// Tables lues en partie : dit au lieu de rester silencieux.
	b.Add("mirador_snmp_tables_incompletes", float64(incompletes))
	if trouves == 0 {
		return errors.New("aucune valeur reçue (OID absents : préréglage ou droits de l'utilisateur SNMP ?)")
	}
	return nil
}

// lireScalaires : valeurs simples (GET), 30 au plus. Une erreur : pas de
// réponse (adresse, utilisateur, mots de passe…).
func lireScalaires(src Source, oids []string) ([]gosnmp.SnmpPDU, error) {
	pkt, err := src.Get(oids)
	if err != nil {
		return nil, err
	}
	if pkt.Error == gosnmp.NoError || len(oids) < 2 {
		return pkt.Variables, nil
	}
	// SNMP v1 : un seul OID absent (noSuchName) fait échouer toute la
	// demande ; on redemande OID par OID (vieux équipements).
	var vars []gosnmp.SnmpPDU
	for _, o := range oids {
		if p1, err := src.Get([]string{o}); err == nil && p1.Error == gosnmp.NoError {
			vars = append(vars, p1.Variables...)
		}
	}
	return vars, nil
}

// emettre : une valeur SNMP en métrique (nombre, ou « info » pour un texte).
func emettre(b *metrics.Batch, nom string, estTexte bool, pdu gosnmp.SnmpPDU, labels []metrics.Label) bool {
	switch pdu.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return false
	}
	if estTexte {
		t := texte(pdu.Value)
		if t == "" {
			return false
		}
		b.Add(nom, 1, append(labels, metrics.L(nom, t))...)
		return true
	}
	var v float64
	switch pdu.Type {
	case gosnmp.OpaqueFloat, gosnmp.OpaqueDouble:
		// Nombres à virgule : charges de l'onduleur des NAS Synology (SPEC § 332).
		switch x := pdu.Value.(type) {
		case float32:
			v = float64(x)
		case float64:
			v = x
		default:
			return false
		}
	default:
		var ok bool
		if v, ok = entierSNMP(pdu); !ok {
			return false
		}
	}
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return false
	}
	b.Add(nom, v, labels...)
	return true
}

// texte : chaîne SNMP lisible (UTF-8 valide, caractères de contrôle retirés,
// 128 caractères au plus).
func texte(v any) string {
	var brut []byte
	switch x := v.(type) {
	case []byte:
		brut = x
	case string:
		brut = []byte(x)
	default:
		return ""
	}
	brut = bytes.ToValidUTF8(bytes.TrimRight(brut, "\x00"), []byte("?"))
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(string(brut)))
	for len(s) > maxTexte {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// errAssez : arrête une marche SNMP arrivée à sa borne.
var errAssez = errors.New("borne atteinte")

// marcherBorne : marche d'une table, arrêtée à max réponses (relecture du
// 21/11 : BulkWalkAll chargeait tout avant de couper ; un équipement bogué
// aux OID sans fin faisait grossir la mémoire sans borne).
// L'erreur dit si la marche a été coupée (borne atteinte comprise).
func marcherBorne(src Source, racine string, max int) ([]gosnmp.SnmpPDU, error) {
	if max <= 0 {
		return nil, errAssez
	}
	m, ok := src.(interface {
		BulkWalk(string, gosnmp.WalkFunc) error
	})
	if !ok {
		v, err := src.BulkWalkAll(racine)
		if len(v) > max {
			return v[:max], errAssez
		}
		return v, err
	}
	var v []gosnmp.SnmpPDU
	err := m.BulkWalk(racine, func(pdu gosnmp.SnmpPDU) error {
		if len(v) >= max {
			return errAssez
		}
		// Texte coupé et recopié : sinon chaque valeur garderait en mémoire
		// tout le paquet reçu (64 Ko), et un équipement qui répond avec
		// d'énormes textes ferait tuer le collecteur (SPEC § 435).
		if b, ok := pdu.Value.([]byte); ok {
			pdu.Value = bytes.Clone(b[:min(len(b), tailleMaxValeur)])
		}
		v = append(v, pdu)
		return nil
	})
	return v, err
}

// tailleMaxValeur : les plus longues valeurs utiles (listes de ports d'un
// VLAN) font 512 octets.
const tailleMaxValeur = 1024

// dureeMaxReleve : un relevé complet (toutes les tables) ne dure jamais plus.
const dureeMaxReleve = 60 * time.Second

// periodeTopologie : intervalle minimal entre deux relevés de topologie.
const periodeTopologie = 5 * time.Minute

// --- Relevé périodique d'une cible ---------------------------------------------------

// Releveur : relève une cible à son rythme et passe chaque lot à Envoyer.
type Releveur struct {
	Cible   config.CibleSNMP
	Envoyer func(*metrics.Batch)
	Journal *slog.Logger
	// Ouvrir : source SNMP (réseau par défaut ; remplaçable dans les tests).
	Ouvrir func(config.CibleSNMP) (Source, func(), error)
}

// Tourner : un relevé tout de suite, puis à chaque intervalle.
func (r *Releveur) Tourner(ctx context.Context) {
	intervalle := time.Duration(r.Cible.Intervalle)
	if intervalle == 0 {
		intervalle = config.IntervalleSNMPDefaut
	}
	ouvrir := r.Ouvrir
	if ouvrir == nil {
		ouvrir = OuvrirReseau
	}
	t := time.NewTicker(intervalle)
	defer t.Stop()
	dernierEchec := ""
	// Topologie (SPEC § 214.6) : au premier relevé, puis toutes les 5 min
	// au plus (la disposition du réseau change peu).
	tousLes := max(1, int((periodeTopologie+intervalle-1)/intervalle))
	cycle := 0
	for {
		avecTopo := r.Cible.Topologie && cycle%tousLes == 0
		cycle++
		debut := time.Now()
		b := metrics.NewBatch(256, []metrics.Label{metrics.L("instance", r.Cible.Machine), metrics.L("job", "snmp")})
		b.Reset(debut.UnixMilli())
		err := func() error {
			src, fermer, err := ouvrir(r.Cible)
			if err != nil {
				return err
			}
			defer fermer()
			// Arrêt du collecteur et durée bornée transmis à gosnmp (relecture
			// du 21/11 : un équipement lent retardait l'arrêt au-delà du délai
			// de systemd, et les derniers lots étaient perdus).
			if g := sessionDe(src); g != nil {
				ctxReleve, fin := context.WithTimeout(ctx, dureeMaxReleve)
				defer fin()
				g.Context = ctxReleve
			}
			err = Releve(src, r.Cible.Prereglage, b)
			if err == nil && avecTopo {
				Topologie(src, b)
			}
			return err
		}()
		if err != nil && ctx.Err() != nil {
			return // relevé coupé par l'arrêt : pas de faux « up=0 »
		}
		up := 1.0
		if err != nil {
			up = 0
			// Comparé sans les adresses (relecture du 21/11 : le port local
			// UDP change à chaque essai ; la même panne était écrite toutes
			// les 30 s, ~2 900 lignes par jour et par cible).
			if forme := sansAdresses(err.Error()); forme != dernierEchec {
				if r.Journal != nil {
					r.Journal.Warn("SNMP : relevé en échec", "equipement", r.Cible.Machine, "erreur", err)
				}
				dernierEchec = forme
			}
		} else {
			dernierEchec = ""
		}
		b.Add("up", up)
		b.Add("snmp_scrape_duration_seconds", time.Since(debut).Seconds())
		r.Envoyer(b)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sessionV1 : SNMP v1 n'a pas de GETBULK : les tables sont lues par
// GETNEXT (Walk), plus lent mais compris des plus vieux équipements.
type sessionV1 struct{ g *gosnmp.GoSNMP }

func (s sessionV1) Get(oids []string) (*gosnmp.SnmpPacket, error)  { return s.g.Get(oids) }
func (s sessionV1) BulkWalkAll(r string) ([]gosnmp.SnmpPDU, error) { return s.g.WalkAll(r) }
func (s sessionV1) BulkWalk(r string, f gosnmp.WalkFunc) error     { return s.g.Walk(r, f) }

// sessionDe : session gosnmp derrière une source (nil dans les tests).
func sessionDe(src Source) *gosnmp.GoSNMP {
	switch x := src.(type) {
	case *gosnmp.GoSNMP:
		return x
	case sessionV1:
		return x.g
	}
	return nil
}

// Protocoles v3 : noms de l'interface → gosnmp (tous ceux qu'il connaît).
var (
	protocolesAuth = map[string]gosnmp.SnmpV3AuthProtocol{"MD5": gosnmp.MD5, "SHA": gosnmp.SHA, "SHA224": gosnmp.SHA224,
		"SHA256": gosnmp.SHA256, "SHA384": gosnmp.SHA384, "SHA512": gosnmp.SHA512}
	protocolesChiffrement = map[string]gosnmp.SnmpV3PrivProtocol{"DES": gosnmp.DES, "AES": gosnmp.AES, "AES192": gosnmp.AES192,
		"AES256": gosnmp.AES256, "AES192C": gosnmp.AES192C, "AES256C": gosnmp.AES256C}
)

// OuvrirReseau : session SNMP vers la cible (UDP, 5 s, 1 essai de plus),
// en v1, v2c ou v3 (authPriv, authNoPriv, noAuthNoPriv) selon la cible.
// Un secret encore chiffré (le serveur n'a pas pu le déchiffrer) est refusé.
func OuvrirReseau(c config.CibleSNMP) (Source, func(), error) {
	for _, s := range []string{c.MotDePasse, c.CleChiffre, c.Communaute} {
		if strings.HasPrefix(s, config.PrefixeSecretChiffre) {
			return nil, nil, errors.New("mots de passe SNMP non déchiffrés par le serveur")
		}
	}
	hote, port, err := net.SplitHostPort(c.Adresse)
	if err != nil {
		hote, port = c.Adresse, "161"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, nil, err
	}
	g := &gosnmp.GoSNMP{Target: hote, Port: uint16(n), Timeout: 5 * time.Second, Retries: 1, MaxRepetitions: 25,
		// Adresse réellement jointe : du LAN seulement, même donnée par un
		// nom (revue du 28/11).
		Control: controleLAN}
	switch c.VersionSNMP() {
	case config.SNMPv1:
		g.Version, g.Community = gosnmp.Version1, c.Communaute
	case config.SNMPv2c:
		g.Version, g.Community = gosnmp.Version2c, c.Communaute
	default:
		g.Version, g.SecurityModel = gosnmp.Version3, gosnmp.UserSecurityModel
		usm := &gosnmp.UsmSecurityParameters{UserName: c.Utilisateur}
		switch c.NiveauSNMP() {
		case config.NoAuthNoPriv:
			g.MsgFlags = gosnmp.NoAuthNoPriv
		case config.AuthNoPriv:
			g.MsgFlags = gosnmp.AuthNoPriv
			usm.AuthenticationProtocol, usm.AuthenticationPassphrase = protocolesAuth[c.Auth], c.MotDePasse
		default:
			g.MsgFlags = gosnmp.AuthPriv
			usm.AuthenticationProtocol, usm.AuthenticationPassphrase = protocolesAuth[c.Auth], c.MotDePasse
			usm.PrivacyProtocol, usm.PrivacyPassphrase = protocolesChiffrement[c.Chiffrement], c.CleChiffre
		}
		g.SecurityParameters = usm
	}
	if err := g.Connect(); err != nil {
		return nil, nil, err
	}
	fermer := func() { _ = g.Conn.Close() }
	if g.Version == gosnmp.Version1 {
		return sessionV1{g}, fermer, nil
	}
	return g, fermer, nil
}

// controleLAN : contrôle de l'adresse jointe (remplaçable dans les tests).
var controleLAN = config.ControleLAN

// sansAdresses : texte d'erreur sans les adresses (pour reconnaître la même
// panne d'un essai à l'autre). Commun au collecteur (revue du 16/12).
var sansAdresses = adresses.SansAdresses
