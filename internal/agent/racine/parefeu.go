// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"errors"
	"regexp"
	"strings"
)

// PareFeu : politique par défaut de la chaîne INPUT (même logique
// qu'obs-firewall.sh, SPEC.md § 4.2).
type PareFeu struct {
	Outil     string `json:"outil"`     // iptables, nftables, aucun
	Politique string `json:"politique"` // DROP, REJECT, ACCEPT, AUCUNE
	Regles    int    `json:"regles"`    // nombre de règles dans INPUT
	// Gestion : outil qui pose les règles (ufw, firewalld), vide sinon.
	Gestion string `json:"gestion,omitempty"`
	// Journal : règles qui journalisent les paquets (SPEC § 136) ; nil :
	// assistant trop ancien pour le dire.
	Journal *JournalPareFeu `json:"journal,omitempty"`
	// IPv6 : politique d'INPUT pour IPv6 (ip6tables, ou nftables en table
	// « inet » / « ip6 ») ; nil : inconnue (assistant ancien, ou lecture
	// impossible). Demande du 16/12 (SPEC § 229) : une machine du LAN peut
	// bloquer en IPv4 et tout laisser passer en IPv6 (ip6tables oublié),
	// alors que son IPv6 globale est joignable depuis Internet si la box
	// laisse passer.
	IPv6 *PolitiqueIP `json:"ipv6,omitempty"`
}

// PolitiqueIP : outil, politique et nombre de règles d'INPUT (une famille).
type PolitiqueIP struct {
	Outil     string `json:"outil"`     // ip6tables, nftables, aucun
	Politique string `json:"politique"` // DROP, REJECT, ACCEPT, AUCUNE
	Regles    int    `json:"regles"`
}

// Restrictif dit si la politique bloque par défaut.
func (p *PolitiqueIP) Restrictif() bool {
	return p.Politique == "DROP" || p.Politique == "REJECT"
}

// JournalPareFeu : règles de journalisation trouvées (LOG, NFLOG, log).
type JournalPareFeu struct {
	Regles     int      `json:"regles"`
	SansLimite int      `json:"sans_limite"` // sans limite de débit
	Prefixes   []string `json:"prefixes,omitempty"`
}

// Bornes des préfixes rapportés.
const (
	maxPrefixesJournal = 10
	maxTaillePrefixe   = 40
)

// Restrictif dit si la politique bloque par défaut.
func (p *PareFeu) Restrictif() bool {
	return p.Politique == "DROP" || p.Politique == "REJECT"
}

// lirePareFeu : iptables d'abord (couvre ufw et iptables-nft), puis nftables
// natif si iptables n'a rien donné de restrictif.
func lirePareFeu(prog programmes) (*PareFeu, error) {
	pf := &PareFeu{Outil: "aucun", Politique: "AUCUNE", Journal: &JournalPareFeu{}}
	// nft list ruleset lu une fois au plus (IPv4 et IPv6).
	var rs []byte
	var errNft error
	nftLu := false
	nft := func() ([]byte, error) {
		if !nftLu {
			rs, errNft = prog.nftRuleset()
			nftLu = true
		}
		return rs, errNft
	}
	defer func() { pf.IPv6 = lireIPv6(prog, nft) }()
	sortie, errIpt := prog.iptablesInput()
	if errIpt == nil {
		if pol, n, ok := analyserIptables(sortie); ok {
			pf.Outil, pf.Politique, pf.Regles = "iptables", pol, n
		}
		journalIptables(sortie, pf)
	}
	// nftables natif : lu si iptables n'a rien donné de restrictif, ou pour
	// trouver une journalisation qu'iptables ne montre pas.
	if !pf.Restrictif() || pf.Journal.Regles == 0 {
		if rs, err := nft(); err == nil {
			if n, pol := analyserNft(rs, "ip"); pol != "" && !pf.Restrictif() {
				pf.Outil, pf.Politique, pf.Regles = "nftables", pol, n
			}
			journalNft(rs, pf)
		} else if errIpt != nil {
			// Ni iptables ni nft utilisables : on ne sait rien.
			if errors.Is(errIpt, errAbsent) && errors.Is(err, errAbsent) {
				return pf, nil // aucun outil : politique « AUCUNE », alerte voulue
			}
			if errors.Is(errIpt, errAbsent) {
				return nil, err
			}
			return nil, errIpt
		} else if !pf.Restrictif() && !errors.Is(err, errAbsent) {
			// iptables laisse tout passer, mais nft est là et ne se lit pas : il
			// bloque peut-être. Inconnu, jamais « ACCEPT » (SPEC § 625).
			return nil, err
		}
	}
	return pf, nil
}

// lireIPv6 : ip6tables d'abord, puis nftables natif (tables « inet » et
// « ip6 ») si ip6tables n'a rien donné de restrictif. nil : on ne sait pas.
func lireIPv6(prog programmes, nft func() ([]byte, error)) *PolitiqueIP {
	p := &PolitiqueIP{Outil: "aucun", Politique: "AUCUNE"}
	sortie, errIpt := prog.ip6tablesInput()
	if errIpt == nil {
		if pol, n, ok := analyserIptables(sortie); ok {
			p.Outil, p.Politique, p.Regles = "ip6tables", pol, n
		}
	}
	if p.Restrictif() {
		return p
	}
	rs, err := nft()
	switch {
	case err == nil:
		if n, pol := analyserNft(rs, "ip6"); pol != "" {
			p.Outil, p.Politique, p.Regles = "nftables", pol, n
		}
	case !errors.Is(err, errAbsent) || errIpt != nil && !errors.Is(errIpt, errAbsent):
		return nil // un outil présent mais illisible : inconnu
	}
	return p
}

var (
	reLogPrefixe = regexp.MustCompile(`--(?:log|nflog)-prefix\s+(?:"([^"]*)"|(\S+))`)
	reNftPrefixe = regexp.MustCompile(`\blog\b.*?\bprefix\s+"([^"]*)"`)
	reNftLog     = regexp.MustCompile(`(^|\s)log(\s|$)`)
)

// journalIptables : règles « -j LOG » ou « -j NFLOG » de toutes les chaînes
// (sortie de « iptables -S ») ; chaînes « ufw-… » : règles posées par ufw.
func journalIptables(sortie []byte, pf *PareFeu) {
	sc := bufio.NewScanner(bytes.NewReader(sortie))
	for sc.Scan() {
		l := sc.Text()
		if strings.Contains(l, " ufw-") || strings.HasPrefix(l, "-N ufw-") {
			pf.Gestion = "ufw"
		}
		if strings.Contains(l, "IN_public") || strings.Contains(l, "INPUT_direct") {
			pf.Gestion = "firewalld"
		}
		if !strings.HasPrefix(l, "-A ") || (!strings.Contains(l, " -j LOG") && !strings.Contains(l, " -j NFLOG")) {
			continue
		}
		p := ""
		if m := reLogPrefixe.FindStringSubmatch(l); m != nil {
			p = m[1] + m[2]
		}
		noterJournal(pf.Journal, p, strings.Contains(l, "-m limit") || strings.Contains(l, "-m hashlimit"))
	}
}

// lignesNft : une règle peut porter des milliers de ports sur une seule ligne ;
// coupée là, la lecture perdrait tout ce qui suit.
func lignesNft(b []byte) *bufio.Scanner {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, tailleMaxSortie)
	return sc
}

// journalNft : instructions « log » de « nft list ruleset ».
func journalNft(rs []byte, pf *PareFeu) {
	sc := lignesNft(rs)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "table inet firewalld") || strings.HasPrefix(l, "table ip firewalld") {
			pf.Gestion = "firewalld"
		}
		if strings.HasPrefix(l, "chain ") || strings.HasPrefix(l, "type ") || !reNftLog.MatchString(l) {
			continue
		}
		p := ""
		if m := reNftPrefixe.FindStringSubmatch(l); m != nil {
			p = m[1]
		}
		noterJournal(pf.Journal, p, strings.Contains(l, "limit rate"))
	}
}

// noterJournal : une règle de journalisation (préfixe nettoyé et borné).
func noterJournal(j *JournalPareFeu, prefixe string, limite bool) {
	j.Regles++
	if !limite {
		j.SansLimite++
	}
	prefixe = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, strings.TrimSpace(prefixe))
	if prefixe == "" || len(prefixe) > maxTaillePrefixe || len(j.Prefixes) >= maxPrefixesJournal {
		return
	}
	for _, x := range j.Prefixes {
		if x == prefixe {
			return
		}
	}
	j.Prefixes = append(j.Prefixes, prefixe)
}

// analyserIptables lit « iptables -S » : ligne « -P INPUT DROP » et lignes
// « -A INPUT ... ». Politique ACCEPT, mais dernière règle qui refuse tout
// (firewalld en iptables, « -A INPUT -j REJECT ») : c'est ce refus qui est
// rendu (bug n° 26 du 25/12).
func analyserIptables(sortie []byte) (politique string, regles int, ok bool) {
	chaines := map[string][]regleFiltre{}
	sc := bufio.NewScanner(bytes.NewReader(sortie))
	for sc.Scan() {
		champs := strings.Fields(sc.Text())
		switch {
		case len(champs) >= 3 && champs[0] == "-P" && champs[1] == "INPUT":
			politique, ok = champs[2], true
		case len(champs) >= 2 && champs[0] == "-A":
			if champs[1] == "INPUT" {
				regles++
			}
			if r, utile := regleIptables(sc.Text(), champs); utile {
				chaines[champs[1]] = append(chaines[champs[1]], r)
			}
		}
	}
	if ok && politique == "ACCEPT" {
		if v := verdictDefaut(chaines, "INPUT", map[string]string{}); v == "DROP" || v == "REJECT" {
			politique = v
		}
	}
	return politique, regles, ok
}

// --- Refus final d'une chaîne (politique « accept » suivie d'un refus) ---------------

// regleFiltre : une règle utile pour savoir ce que devient un paquet
// qu'aucune règle précise ne concerne.
type regleFiltre struct {
	verdict string // ACCEPT, DROP, REJECT, RETURN, JUMP, GOTO
	cible   string // chaîne de JUMP et GOTO
	// condition : règle valable pour une partie des paquets seulement ;
	// gardée uniquement si elle fait quitter la chaîne (RETURN, GOTO).
	condition bool
}

var (
	reCommentaireIpt = regexp.MustCompile(`-m comment --comment (?:"(?:[^"\\]|\\.)*"|\S+)\s*`)
	reNftSansEffet   = regexp.MustCompile(`^(?:counter(?: packets \d+ bytes \d+)?|log(?: (?:prefix "[^"]*"|(?:level|group|snaplen|queue-threshold) \S+|flags(?: (?:tcp|ip|skuid|ether|all|sequence|options|,|sequence,options))+))*)\s+`)
	reNftSortie      = regexp.MustCompile(`\b(?:return|goto)\b`)
)

// regleIptables : « -A chaîne -j CIBLE » (sans condition), ou une règle avec
// condition qui quitte la chaîne ; faux : règle sans intérêt ici.
func regleIptables(ligne string, champs []string) (regleFiltre, bool) {
	if strings.Contains(ligne, "--comment") {
		champs = strings.Fields(reCommentaireIpt.ReplaceAllString(ligne, ""))
	}
	for i := 2; i+1 < len(champs); i++ {
		if champs[i] != "-j" && champs[i] != "-g" {
			continue
		}
		r := regleFiltre{verdict: "JUMP", cible: champs[i+1], condition: i > 2}
		if champs[i] == "-g" {
			r.verdict = "GOTO"
		} else {
			switch r.cible {
			case "ACCEPT", "DROP", "REJECT", "RETURN":
				r.verdict = r.cible
			case "NFQUEUE", "QUEUE": // un programme décide : jamais dit « fermé »
				r.verdict = "ACCEPT"
			}
		}
		return r, !r.condition || r.verdict == "RETURN" || r.verdict == "GOTO"
	}
	return regleFiltre{}, false
}

// regleNft : comme regleIptables, pour une ligne de « nft list ruleset ».
func regleNft(ligne string) (regleFiltre, bool) {
	for {
		reste := reNftSansEffet.ReplaceAllString(ligne, "")
		if reste == ligne {
			break
		}
		ligne = reste
	}
	champs := strings.Fields(ligne)
	if len(champs) == 0 {
		return regleFiltre{}, false
	}
	switch champs[0] {
	case "accept", "queue":
		return regleFiltre{verdict: "ACCEPT"}, true
	case "drop", "reject", "return":
		return regleFiltre{verdict: strings.ToUpper(champs[0])}, true
	case "jump", "goto":
		if len(champs) > 1 {
			return regleFiltre{verdict: strings.ToUpper(champs[0]), cible: champs[1]}, true
		}
	}
	if reNftSortie.MatchString(ligne) {
		return regleFiltre{verdict: "RETURN", condition: true}, true
	}
	return regleFiltre{}, false
}

// verdictDefaut suit les règles sans condition d'une chaîne : ACCEPT, DROP,
// REJECT, ou « » (fin de chaîne : la suite est décidée par l'appelant).
// Prudent : si une partie des paquets a pu quitter la chaîne avant (RETURN
// avec condition, comme « ufw-not-local »), un refus trouvé ensuite n'est
// pas compté. Une machine ouverte n'est donc jamais dite fermée.
// vus : chaînes déjà suivies (une seule fois chacune, pas de boucle).
func verdictDefaut(chaines map[string][]regleFiltre, nom string, vus map[string]string) string {
	if v, ok := vus[nom]; ok {
		return v
	}
	vus[nom] = ""
	v := suivreChaine(chaines, nom, vus)
	vus[nom] = v
	return v
}

func suivreChaine(chaines map[string][]regleFiltre, nom string, vus map[string]string) string {
	incertain := false
	refus := func(v string) string {
		if incertain && v != "ACCEPT" {
			return ""
		}
		return v
	}
	for _, r := range chaines[nom] {
		switch {
		case r.condition:
			incertain = true
		case r.verdict == "RETURN":
			return ""
		case r.verdict == "GOTO":
			return refus(verdictDefaut(chaines, r.cible, vus))
		case r.verdict == "JUMP":
			if v := verdictDefaut(chaines, r.cible, vus); v != "" {
				return refus(v)
			}
		default:
			return refus(r.verdict)
		}
	}
	return ""
}

// reTableFamille : « table inet filter { », « table ip6 x { ».
var reTableFamille = regexp.MustCompile(`^table\s+(\S+)\s`)

// Chaîne accrochée à l'arrivée des paquets : politique « drop », ou chaîne
// de filtrage dont la dernière règle peut tout refuser.
var (
	reHookInputDrop   = regexp.MustCompile(`(?i)hook\s+input\b.*\bpolicy\s+drop`)
	reHookInputFiltre = regexp.MustCompile(`(?i)^type\s+filter\s+hook\s+input\b`)
)

// analyserNft cherche, dans les tables qui voient la famille demandée
// (« ip » ou « ip6 » ; les tables « inet » voient les deux), une chaîne
// accrochée à « input » qui bloque par défaut : « policy drop » (DROP), ou
// refus final sans condition (firewalld : « policy accept » puis « reject
// with icmpx admin-prohibited »). Vide : rien qui bloque par défaut.
// regles : nombre de règles des chaînes « input » de ces tables.
func analyserNft(ruleset []byte, famille string) (regles int, politique string) {
	var chaines map[string][]regleFiltre // de la table en cours
	var entrees []string                 // ses chaînes de filtrage accrochées à « input »
	finTable := func() {
		for _, nom := range entrees {
			if v := verdictDefaut(chaines, nom, map[string]string{}); politique == "" && (v == "DROP" || v == "REJECT") {
				politique = v
			}
		}
		chaines, entrees = map[string][]regleFiltre{}, nil
	}
	finTable()
	dansTable, dansChaine, estInput, chaine := false, false, false, ""
	sc := lignesNft(ruleset)
	for sc.Scan() {
		ligne := strings.TrimSpace(sc.Text())
		if m := reTableFamille.FindStringSubmatch(ligne + " "); m != nil && !strings.HasPrefix(sc.Text(), "\t") {
			finTable()
			dansTable, dansChaine, estInput = m[1] == "inet" || m[1] == famille, false, false
			continue
		}
		if !dansTable {
			continue
		}
		switch {
		case strings.HasPrefix(ligne, "chain "):
			dansChaine, estInput = true, false
			chaine, _, _ = strings.Cut(strings.TrimPrefix(ligne, "chain "), " ")
		case !dansChaine || ligne == "":
		case strings.Contains(ligne, "hook input"):
			estInput = true
			if reHookInputDrop.MatchString(ligne) {
				politique = "DROP"
			} else if reHookInputFiltre.MatchString(ligne) {
				entrees = append(entrees, chaine)
			}
		case ligne == "}":
			dansChaine, estInput = false, false
		default:
			if estInput {
				regles++
			}
			if r, utile := regleNft(ligne); utile {
				chaines[chaine] = append(chaines[chaine], r)
			}
		}
	}
	finTable()
	return regles, politique
}
