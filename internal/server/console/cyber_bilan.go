// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
)

// Bilan de sécurité d'une machine (SPEC § 513) : des contrôles simples, une
// note sur 100, et comment corriger. L'agent répond bon ou pas bon (métrique
// mirador_controle) ; le serveur ajoute ce qu'il sait déjà (SSH, pare-feu,
// mises à jour…). Rien n'est changé sur les machines.

// controleBilan : ce que mirador vérifie. Textes en français, traduits à
// l'affichage.
type controleBilan struct {
	ID, Titre, Pourquoi, Corriger string
	Rate                          string // le titre quand c'est raté
	Poids                         int    // 1 utile, 2 important, 3 très important
	Grave                         bool   // raté : la note ne dépasse pas 59, et le point est aussi dans « À traiter »
	Serveur                       bool   // calculé ici, pas par l'agent
}

// catalogueBilan : ordre d'affichage à poids égal.
var catalogueBilan = []controleBilan{
	// Connexions et comptes.
	{ID: "ssh-vide", Serveur: true, Poids: 3, Grave: true, Titre: "SSH : pas de mot de passe vide",
		Rate:     "SSH : mots de passe vides acceptés",
		Pourquoi: "Un compte sans mot de passe ouvrirait la machine à tout le monde.",
		Corriger: "Dans /etc/ssh/sshd_config : « PermitEmptyPasswords no », puis « systemctl reload ssh »."},
	{ID: "ssh-root", Serveur: true, Poids: 3, Grave: true, Titre: "SSH : root pas ouvert par mot de passe",
		Rate:     "SSH : root peut se connecter avec un mot de passe",
		Pourquoi: "root est le premier compte essayé par les robots.",
		Corriger: "Dans /etc/ssh/sshd_config : « PermitRootLogin prohibit-password » (clé seulement) ou « no », puis « systemctl reload ssh ». Garder une session ouverte pendant l'essai."},
	{ID: "ssh-mdp", Serveur: true, Poids: 2, Titre: "SSH : clés seulement",
		Rate:     "SSH : mots de passe acceptés",
		Pourquoi: "Un mot de passe se devine, pas une clé.",
		Corriger: "Une fois votre clé installée : « PasswordAuthentication no » et « KbdInteractiveAuthentication no » dans /etc/ssh/sshd_config, puis « systemctl reload ssh »."},
	{ID: "essais-ssh", Poids: 2, Titre: "Essais de mot de passe SSH arrêtés",
		Rate:     "Essais de mot de passe SSH pas arrêtés",
		Pourquoi: "Sans frein, un robot essaie des milliers de mots de passe par jour.",
		Corriger: "Installer CrowdSec ou fail2ban, ou n'accepter que les clés SSH."},
	{ID: "comptes-sans-mdp", Poids: 3, Grave: true, Titre: "Pas de compte sans mot de passe",
		Rate:     "Comptes sans mot de passe",
		Pourquoi: "N'importe qui sur la machine peut devenir ce compte.",
		Corriger: "« passwd compte » pour en mettre un, ou « passwd -l compte » pour le bloquer."},
	{ID: "comptes-mdp-faible", Poids: 2, Titre: "Mots de passe gardés avec une méthode solide",
		Rate:     "Mots de passe gardés avec une méthode trop faible",
		Pourquoi: "MD5 et DES se cassent en quelques heures si le fichier des mots de passe est volé.",
		Corriger: "Changer le mot de passe de ces comptes (« passwd compte ») : le nouveau est gardé avec la méthode actuelle."},
	{ID: "root-en-plus", Serveur: true, Poids: 3, Grave: true, Titre: "Un seul compte root",
		Rate:     "Autre compte avec les droits de root",
		Pourquoi: "Un autre compte de numéro 0 a tous les droits, sans se faire remarquer.",
		Corriger: "Chercher d'où vient ce compte ; s'il ne sert à rien, le bloquer (« passwd -l compte ») puis le supprimer."},
	{ID: "sudo", Serveur: true, Poids: 2, Titre: "sudo demande un mot de passe",
		Rate:     "sudo sans mot de passe",
		Pourquoi: "Un programme lancé par ce compte devient root sans rien demander.",
		Corriger: "Retirer « NOPASSWD: » dans /etc/sudoers ou /etc/sudoers.d (avec visudo)."},
	// Mises à jour.
	{ID: "majs", Serveur: true, Poids: 3, Titre: "Mises à jour de sécurité installées",
		Rate:     "Mises à jour de sécurité en attente",
		Pourquoi: "Une faille connue est utilisée par les robots en quelques jours.",
		Corriger: "Debian, Ubuntu : « apt update && apt upgrade ». Red Hat, Rocky, Alma : « dnf upgrade »."},
	{ID: "faille", Serveur: true, Poids: 3, Grave: true, Titre: "Pas de faille déjà exploitée",
		Rate:     "Failles déjà exploitées, correction disponible",
		Pourquoi: "Des attaquants s'en servent en ce moment (liste de la CISA).",
		Corriger: "Installer les mises à jour de sécurité de cette machine en premier."},
	{ID: "maj-auto", Poids: 2, Titre: "Mises à jour de sécurité automatiques",
		Rate:     "Pas de mises à jour de sécurité automatiques",
		Pourquoi: "Les corrections arrivent sans attendre que quelqu'un y pense.",
		Corriger: "Debian, Ubuntu : « apt install unattended-upgrades » puis « dpkg-reconfigure -plow unattended-upgrades ». Red Hat, Rocky, Alma : « dnf install dnf-automatic » puis « systemctl enable --now dnf-automatic-install.timer »."},
	{ID: "redemarrage", Serveur: true, Poids: 2, Titre: "Pas de redémarrage en attente",
		Rate:     "Redémarrage en attente",
		Pourquoi: "Une mise à jour du noyau ne protège qu'après le redémarrage.",
		Corriger: "Redémarrer la machine à un moment calme."},
	{ID: "support", Serveur: true, Poids: 3, Titre: "Système encore corrigé",
		Rate:     "Système qui ne reçoit plus de corrections",
		Pourquoi: "Après la fin de support, les nouvelles failles ne sont plus corrigées.",
		Corriger: "Prévoir une montée de version. Support payant (ESM, ELTS) : écrire sa date sur la fiche de la machine."},
	{ID: "depots", Poids: 2, Titre: "Paquets signés",
		Rate:     "Dépôts de paquets sans signature",
		Pourquoi: "Sans signature, un paquet modifié en route s'installe quand même.",
		Corriger: "apt : retirer « trusted=yes » et ajouter la clé du dépôt (« signed-by= »). dnf : « gpgcheck=1 »."},
	// Réseau.
	{ID: "parefeu", Serveur: true, Poids: 3, Titre: "Pare-feu fermé par défaut",
		Rate:     "Pare-feu ouvert par défaut",
		Pourquoi: "Un service installé demain ne sera pas ouvert à tout le réseau sans que vous le vouliez.",
		Corriger: "ufw : autoriser d'abord SSH (« ufw allow OpenSSH »), puis « ufw enable ». nftables, iptables : politique « drop » en entrée."},
	{ID: "bases", Serveur: true, Poids: 3, Titre: "Bases de données pas ouvertes au réseau",
		Rate:     "Bases de données ouvertes à tout le réseau",
		Pourquoi: "Redis, MongoDB ou Elasticsearch ouverts sont vidés ou chiffrés en quelques heures.",
		Corriger: "Faire écouter le service sur 127.0.0.1 seulement. Avec Docker : « 127.0.0.1:5432:5432 »."},
	{ID: "vieux-services", Serveur: true, Poids: 2, Titre: "Pas de service sans chiffrement",
		Rate:     "Services sans chiffrement",
		Pourquoi: "Avec telnet, FTP ou rsh, le mot de passe passe en clair sur le réseau.",
		Corriger: "Les remplacer par SSH et SFTP, puis désinstaller l'ancien service."},
	{ID: "partage-nfs", Poids: 2, Titre: "Partages NFS limités",
		Rate:     "Partages NFS trop ouverts",
		Pourquoi: "Ouvert à tous, ou avec « no_root_squash », le partage donne les fichiers à n'importe quelle machine du réseau.",
		Corriger: "Dans /etc/exports : écrire les adresses permises à la place de « * », retirer « no_root_squash », puis « exportfs -ra »."},
	{ID: "partage-smb1", Poids: 2, Titre: "Partages Windows sans SMB 1",
		Rate:     "Partages Windows en SMB 1",
		Pourquoi: "SMB 1 est la porte d'entrée de WannaCry.",
		Corriger: "Dans /etc/samba/smb.conf : « server min protocol = SMB2 », puis « systemctl restart smbd »."},
	{ID: "reseau-detours", Poids: 1, Titre: "Pas de détour imposé par le réseau",
		Rate:     "Le réseau peut imposer un détour",
		Pourquoi: "Une machine voisine peut sinon faire passer le trafic par elle.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « net.ipv4.conf.all.accept_redirects=0 » et « net.ipv4.conf.all.accept_source_route=0 », puis « sysctl --system »."},
	{ID: "reseau-usurpation", Poids: 1, Titre: "Adresses imitées refusées",
		Rate:     "Adresses imitées acceptées",
		Pourquoi: "Un paquet qui se dit venir d'un autre réseau est jeté.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « net.ipv4.conf.all.rp_filter=1 » (ou 2 avec plusieurs routes ou un VPN), puis « sysctl --system »."},
	{ID: "reseau-saturation", Poids: 1, Titre: "Protection contre la saturation de connexions",
		Rate:     "Pas de protection contre la saturation de connexions",
		Pourquoi: "Sans elle, des milliers de connexions à moitié ouvertes bloquent la machine.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « net.ipv4.tcp_syncookies=1 », puis « sysctl --system »."},
	// Fichiers et programmes.
	{ID: "droits-shadow", Poids: 3, Grave: true, Titre: "Fichier des mots de passe protégé",
		Rate:     "Fichier des mots de passe lisible par d'autres comptes",
		Pourquoi: "Lisible par tous, il permet d'essayer les mots de passe tranquillement chez soi.",
		Corriger: "« chown root:shadow /etc/shadow /etc/gshadow » puis « chmod 640 » (Red Hat : root:root et 000)."},
	{ID: "droits-comptes", Poids: 3, Grave: true, Titre: "Comptes, sudo et SSH : écrits par root seulement",
		Rate:     "Comptes, sudo ou SSH : fichiers modifiables par d'autres comptes que root",
		Pourquoi: "Qui peut écrire dans ces fichiers se donne les droits root.",
		Corriger: "« chown root:root fichier » et « chmod go-w fichier »."},
	{ID: "droits-taches", Poids: 3, Grave: true, Titre: "Tâches et services : écrits par root seulement",
		Rate:     "Tâches ou services modifiables par d'autres comptes que root",
		Pourquoi: "Ils sont lancés par root : qui les modifie devient root.",
		Corriger: "« chown root:root fichier » et « chmod go-w fichier »."},
	{ID: "droits-programmes", Poids: 3, Grave: true, Titre: "Programmes du système protégés",
		Rate:     "Programmes du système modifiables par tout le monde",
		Pourquoi: "Un programme que tout le monde peut modifier sera lancé un jour par root.",
		Corriger: "« chmod o-w fichier »."},
	{ID: "droits-cles-hote", Poids: 2, Titre: "Clés du serveur SSH protégées",
		Rate:     "Clés du serveur SSH lisibles par d'autres comptes",
		Pourquoi: "Avec elles, une autre machine peut se faire passer pour celle-ci.",
		Corriger: "« chmod 600 /etc/ssh/ssh_host_*_key »."},
	{ID: "droits-personnels", Poids: 2, Titre: "Dossiers personnels et clés SSH protégés",
		Rate:     "Dossiers personnels ou clés SSH modifiables par d'autres comptes",
		Pourquoi: "Un autre compte pourrait y ajouter sa clé SSH.",
		Corriger: "« chmod o-w dossier » et « chmod 700 dossier/.ssh »."},
	{ID: "droits-tmp", Poids: 2, Titre: "/tmp : chacun ne supprime que ses fichiers",
		Rate:     "/tmp : chacun peut supprimer les fichiers des autres",
		Pourquoi: "Sinon un compte peut remplacer le fichier temporaire d'un autre.",
		Corriger: "« chmod 1777 /tmp /var/tmp »."},
	{ID: "socket-docker", Poids: 3, Grave: true, Titre: "Docker fermé aux autres comptes",
		Rate:     "Docker ouvert à tous les comptes",
		Pourquoi: "Parler à Docker donne tous les droits sur la machine.",
		Corriger: "« chmod 660 /run/docker.sock », et retirer ce qui l'ouvre au démarrage."},
	// Noyau et traces.
	{ID: "confinement", Poids: 2, Titre: "AppArmor ou SELinux en marche",
		Rate:     "Ni AppArmor ni SELinux en marche",
		Pourquoi: "Un service piraté reste enfermé dans ce qu'il a le droit de faire.",
		Corriger: "Debian, Ubuntu : « apt install apparmor » puis redémarrer. Red Hat, Rocky, Alma : « SELINUX=enforcing » dans /etc/selinux/config (essayer d'abord « permissive »)."},
	{ID: "noyau-memoire", Poids: 2, Titre: "Mémoire mélangée",
		Rate:     "Mémoire pas mélangée",
		Pourquoi: "Les adresses changent à chaque lancement : une faille est bien plus dure à utiliser.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « kernel.randomize_va_space=2 », puis « sysctl --system »."},
	{ID: "noyau-liens", Poids: 2, Titre: "Liens piégés refusés",
		Rate:     "Liens piégés acceptés",
		Pourquoi: "Un lien posé dans /tmp peut faire écrire root à un autre endroit.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « fs.protected_symlinks=1 » et « fs.protected_hardlinks=1 », puis « sysctl --system »."},
	{ID: "noyau-secrets", Poids: 1, Titre: "Messages du noyau cachés aux autres comptes",
		Rate:     "Messages du noyau lisibles par tous les comptes",
		Pourquoi: "Ils donnent des adresses utiles pour attaquer le noyau.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « kernel.kptr_restrict=1 » et « kernel.dmesg_restrict=1 », puis « sysctl --system »."},
	{ID: "noyau-copies", Poids: 1, Titre: "Pas de copie mémoire des programmes root",
		Rate:     "Copies mémoire des programmes root permises",
		Pourquoi: "Un programme root qui plante laisserait ses secrets lisibles par tous.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « fs.suid_dumpable=0 », puis « sysctl --system »."},
	{ID: "noyau-bpf", Poids: 1, Titre: "eBPF réservé à root",
		Rate:     "eBPF ouvert à tous les comptes",
		Pourquoi: "Plusieurs failles du noyau passaient par là.",
		Corriger: "Dans /etc/sysctl.d/60-securite.conf : « kernel.unprivileged_bpf_disabled=1 », puis « sysctl --system »."},
	{ID: "logs-gardes", Poids: 2, Titre: "Journaux gardés après un redémarrage",
		Rate:     "Journaux perdus à chaque redémarrage",
		Pourquoi: "Sans eux, impossible de savoir ce qui s'est passé.",
		Corriger: "« mkdir -p /var/log/journal » puis « systemctl restart systemd-journald »."},
	{ID: "heure", Serveur: true, Poids: 1, Titre: "Heure réglée par le réseau",
		Rate:     "Heure pas réglée par le réseau",
		Pourquoi: "Une heure fausse casse les certificats, les codes à usage unique et la lecture des logs.",
		Corriger: "« timedatectl set-ntp true », ou installer chrony."},
}

// vieuxServices : ports de services qui font passer le mot de passe en clair.
var vieuxServices = map[string]string{"21": "FTP", "23": "telnet", "512": "rexec", "513": "rlogin", "514": "rsh"}

// noteGrave : au plus, si un contrôle grave est raté.
const noteGrave = 59

// resultatBilan : la réponse d'un contrôle pour une machine.
type resultatBilan struct {
	C               *controleBilan
	Bon             bool
	Detail          string // ce qui ne va pas : chemin, compte, réglage
	Accepte         bool   // « C'est voulu » : hors du calcul
	Ailleurs        bool   // accepté sous une autre clé (À traiter)
	Cle, ClePartout string
}

// bilanMachine : tous les contrôles d'une machine et sa note.
type bilanMachine struct {
	Machine             string
	Note                int
	L                   []resultatBilan // ratés d'abord, les plus importants en premier
	Rates, Voulus, Bons int
	Graves              int
}

// Classe : couleur de la note.
func (b *bilanMachine) Classe() string { return classeNote(b.Note) }

func classeNote(n int) string {
	switch {
	case n >= 80:
		return "ok"
	case n >= 60:
		return "attention"
	}
	return "erreur"
}

// calculer : note = part des points gagnés. Un contrôle accepté ne compte
// pas ; un contrôle grave raté plafonne la note.
func (b *bilanMachine) calculer() {
	gagnes, total := 0, 0
	b.Rates, b.Voulus, b.Bons, b.Graves = 0, 0, 0, 0
	for _, r := range b.L {
		switch {
		case r.Bon:
			b.Bons++
			gagnes += r.C.Poids
			total += r.C.Poids
		case r.Accepte:
			b.Voulus++
		default:
			b.Rates++
			total += r.C.Poids
			if r.C.Grave {
				b.Graves++
			}
		}
	}
	b.Note = 100
	if total > 0 {
		b.Note = int(math.Floor(100 * float64(gagnes) / float64(total))) // 100 seulement si tout est bon
	}
	if b.Graves > 0 {
		b.Note = min(b.Note, noteGrave)
	}
	rang := func(r resultatBilan) int {
		if r.Bon {
			return 2
		} else if r.Accepte {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(b.L, func(x, y resultatBilan) int {
		return cmp.Or(cmp.Compare(rang(x), rang(y)), cmp.Compare(b2i(y.C.Grave), b2i(x.C.Grave)), cmp.Compare(y.C.Poids, x.C.Poids))
	})
}

// controlesAgent : réponses de l'agent, machine → contrôle → réponse. La
// dernière envoyée depuis une heure compte : le détail peut avoir changé.
// La valeur lue est « heure × 10 + réponse ».
func (c *Console) controlesAgent(ctx context.Context, t time.Time) map[string]map[string]resultatBilan {
	out := map[string]map[string]resultatBilan{}
	quand := map[[2]string]float64{}
	for _, e := range c.lireCyber(ctx, "bilan", `max by (instance, id, detail) (max_over_time((floor(timestamp(mirador_controle)) * 10 + mirador_controle)[1h:5m]))`, t) {
		m, id := e.Etiquettes.Get("instance"), e.Etiquettes.Get("id")
		if k := [2]string{m, id}; m == "" || e.Valeur < quand[k] {
			continue
		} else {
			quand[k] = e.Valeur
		}
		if out[m] == nil {
			out[m] = map[string]resultatBilan{}
		}
		out[m][id] = resultatBilan{Bon: math.Mod(e.Valeur, 10) == 1, Detail: e.Etiquettes.Get("detail")}
	}
	// Contrôle qui ne s'applique plus (paquet retiré) : absent du dernier envoi.
	dernier := map[string]float64{}
	for k, v := range quand {
		dernier[k[0]] = max(dernier[k[0]], v)
	}
	for k, v := range quand {
		if v < dernier[k[0]]-600*10 {
			delete(out[k[0]], k[1])
		}
	}
	return out
}

// bilans : une machine par clé. Seulement celles dont l'assistant root répond
// (Linux, agent à jour) : une note sans ces contrôles ne voudrait rien dire.
func (c *Console) bilans(ctx context.Context, t time.Time) map[string]*bilanMachine {
	par := c.controlesAgent(ctx, t)
	if len(par) == 0 {
		return nil
	}
	accepte := clesAcceptees(c.lireCyberAcceptes(ctx))
	anciens := c.anciensNoms()
	// ajouts du serveur ; ailleurs : clé déjà acceptée dans « À traiter ».
	noter := func(m, id string, bon bool, detail string, ailleurs bool) {
		if l := par[m]; l != nil {
			if avant, ok := l[id]; ok && !avant.Bon {
				if bon { // déjà raté pour un autre objet
					return
				}
				detail, ailleurs = joindreDetails(avant.Detail, detail), ailleurs && avant.Ailleurs
			}
			l[id] = resultatBilan{Bon: bon, Detail: detail, Ailleurs: ailleurs}
		}
	}
	for _, x := range c.sshdParMachine(ctx, t) {
		oui := func(genre string) bool { return accepte[genre+"|"+x.machine] }
		noter(x.machine, "ssh-vide", !x.vide, "PermitEmptyPasswords yes", oui("ssh-vide"))
		noter(x.machine, "ssh-root", !x.root, "PermitRootLogin yes", oui("ssh-root"))
		// Accepter un cas plus grave, c'est accepter les mots de passe.
		noter(x.machine, "ssh-mdp", !x.mdp, "PasswordAuthentication yes", oui("ssh-mdp") || oui("ssh-vide") || oui("ssh-root"))
	}
	simple := func(id, expr, detail string, bon func(float64) bool) {
		for m, v := range c.parEtiquetteParc(ctx, expr, t) {
			noter(m, id, bon(v), detail, false)
		}
	}
	simple("parefeu", `max by (instance) (last_over_time(node_firewall_input_policy_drop[1h]))`, "", func(v float64) bool { return v != 0 })
	simple("majs", exprPaquetsSecurite, "", func(v float64) bool { return v == 0 })
	simple("redemarrage", exprRedemarrage, "", func(v float64) bool { return v != 1 })
	simple("heure", `max by (instance) (last_over_time(mirador_heure_synchronisee[1h]))`, "", func(v float64) bool { return v == 1 })
	if c.CVEActive() {
		for m, l := range par {
			if _, ok := l["majs"]; ok {
				noter(m, "faille", true, "", false)
			}
		}
	}
	for _, l := range c.faillesCyber(ctx, t).Lignes {
		noter(l.Machine, "faille", false, l.Texte, false)
	}
	for m := range par {
		noter(m, "root-en-plus", true, "", false)
	}
	for _, x := range cyber.Traces(func(expr string) []alertes.Echantillon { return c.lireCyber(ctx, "traces", expr, t) }) {
		if x.Genre == cyber.TraceRoot {
			noter(x.Machine, "root-en-plus", false, x.Objet, accepte[coupeCle(x.Cle())])
		}
	}
	for m := range c.parEtiquetteParc(ctx, `max by (instance) (last_over_time(mirador_taches_systeme_lues[1h]))`, t) {
		noter(m, "sudo", true, "", false)
	}
	for _, l := range c.sudoCyber(ctx, t)[0].Lignes {
		noter(l.Machine, "sudo", false, l.Objet, accepte[l.Cle] || accepte[l.ClePartout])
	}
	for m, e := range c.echeances(ctx, i18n.FR, "", t) {
		if e.Support.Connue() {
			noter(m, "support", !e.Support.Passee(), strings.TrimSpace(e.Systeme+" · "+e.Support.ISO()), accepte[coupeCle("support|"+m+"|"+e.Support.ISO())])
		}
	}
	for _, e := range c.lireCyber(ctx, "bilan : ports", `max by (instance, port) (last_over_time(mirador_port_ecoute{adresse="*"}[15m]))`, t) {
		m, p := e.Etiquettes.Get("instance"), e.Etiquettes.Get("port")
		noter(m, "bases", portsSensibles[p] == "", portsSensibles[p]+" · tcp/"+p, accepte["port|"+m+"|"+p])
		noter(m, "vieux-services", vieuxServices[p] == "", vieuxServices[p]+" · tcp/"+p, false)
	}
	out := map[string]*bilanMachine{}
	for m, l := range par {
		if anciens[m] != "" {
			continue // renommée : le nouveau nom dit la même chose
		}
		b := &bilanMachine{Machine: m}
		for i := range catalogueBilan {
			k := &catalogueBilan[i]
			r, ok := l[k.ID]
			if !ok {
				continue
			}
			r.C, r.Cle, r.ClePartout = k, coupeCle("bilan|"+m+"|"+k.ID), "bilan*|"+k.ID
			r.Accepte = !r.Bon && (r.Ailleurs || accepte[r.Cle] || accepte[r.ClePartout])
			if r.Bon {
				r.Detail = ""
			}
			b.L = append(b.L, r)
		}
		b.calculer()
		out[m] = b
	}
	return out
}

// joindreDetails : « Redis · tcp/6379, … », court.
func joindreDetails(a, b string) string {
	if a == "" || b == "" || strings.Contains(a, b) {
		return cmp.Or(a, b)
	}
	if len(a) > 120 {
		return strings.TrimSuffix(a, ", …") + ", …"
	}
	return a + ", " + b
}

// parEtiquetteParc : valeur par machine, sans limite de séries.
func (c *Console) parEtiquetteParc(ctx context.Context, expr string, t time.Time) map[string]float64 {
	out := map[string]float64{}
	for _, e := range c.lireCyber(ctx, "bilan", expr, t) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			out[m] = e.Valeur
		}
	}
	return out
}

// bilanCyber : contrôles graves ratés, pour « À traiter ». Ceux que le
// serveur calcule ont déjà leur bloc.
func (c *Console) bilanCyber(ctx context.Context, t time.Time) (out []groupeCyber) {
	par := c.controlesAgent(ctx, t)
	for _, k := range catalogueBilan {
		if !k.Grave || k.Serveur {
			continue
		}
		g := groupeCyber{Gravite: "erreur", Titre: k.Rate, Aide: k.Pourquoi, Corriger: k.Corriger}
		for m, l := range par {
			if r, ok := l[k.ID]; ok && !r.Bon {
				g.Lignes = append(g.Lignes, ligneCyber{Cle: coupeCle("bilan|" + m + "|" + k.ID), ClePartout: "bilan*|" + k.ID, Machine: m, Texte: r.Detail, Lien: lienBilan(m), Voir: "Voir le bilan"})
			}
		}
		out = append(out, g)
	}
	return out
}

func lienBilan(machine string) string {
	return "/cybersecurity?vue=machines&machine=" + url.QueryEscape(machine)
}

// vueBilan : résumé du parc, et la machine choisie.
type vueBilan struct {
	Machine  *bilanMachine // choisie ; nil : le tableau
	Choisie  string        // demandée, même sans bilan
	Moyenne  int
	N        int    // machines notées
	Total    int    // machines approuvées et visibles
	Repartis [3]int // bonnes, moyennes, basses
	Rates    []controleRate
}

// controleRate : un contrôle raté sur plusieurs machines.
type controleRate struct {
	C        *controleBilan
	N        int
	Machines []string
}

func (v vueBilan) Classe() string { return classeNote(v.Moyenne) }

const maxRatesBilan = 6

func resumeBilans(l map[string]*bilanMachine) (v vueBilan) {
	par, somme := map[string]*controleRate{}, 0
	for _, b := range l {
		v.N++
		somme += b.Note
		v.Repartis[map[string]int{"ok": 0, "attention": 1, "erreur": 2}[b.Classe()]]++
		for _, r := range b.L {
			if r.Bon || r.Accepte {
				continue
			}
			if par[r.C.ID] == nil {
				par[r.C.ID] = &controleRate{C: r.C}
			}
			par[r.C.ID].N++
			par[r.C.ID].Machines = append(par[r.C.ID].Machines, b.Machine)
		}
	}
	if v.N > 0 {
		v.Moyenne = somme / v.N
	}
	for _, x := range par {
		slices.SortFunc(x.Machines, comparerNaturel)
		v.Rates = append(v.Rates, *x)
	}
	// Ce qui rapporte le plus de points d'abord.
	slices.SortFunc(v.Rates, func(a, b controleRate) int {
		return cmp.Or(cmp.Compare(b2i(b.C.Grave), b2i(a.C.Grave)), cmp.Compare(b.N*b.C.Poids, a.N*a.C.Poids), cmp.Compare(a.C.ID, b.C.ID))
	})
	v.Rates = v.Rates[:min(len(v.Rates), maxRatesBilan)]
	return v
}

// lireBilans : pour l'onglet Machines.
func (c *Console) lireBilans(ctx context.Context, choisie string, t time.Time) (v vueBilan, par map[string]*bilanMachine) {
	par = c.bilans(ctx, t)
	v = resumeBilans(par)
	ms, err := c.machines(ctx)
	c.lectureRatee(ctx, "bilan : machines", err)
	for _, m := range ms {
		if m.Statut == "approuvee" {
			v.Total++
		}
	}
	v.Choisie, v.Machine = choisie, par[choisie]
	return v, par
}

// reCitation : ce qui est entre guillemets dans « Pour corriger » (français,
// puis anglais) ; le texte est déjà échappé.
var reCitation = regexp.MustCompile(`« ([^»]+) »|“([^”]+)”|(?:"|&#34;)([^"&]+(?:&amp;[^"&]*)*)(?:"|&#34;)`)

// commandes montre les commandes entre guillemets avec les caractères des
// commandes : plus simples à repérer et à copier.
func commandes(texte any) template.HTML {
	var s string
	switch x := texte.(type) {
	case template.HTML:
		s = string(x)
	default:
		s = template.HTMLEscapeString(fmt.Sprint(x))
	}
	return template.HTML(reCitation.ReplaceAllString(s, "<code>$1$2$3</code>")) // #nosec G203 -- texte échappé juste avant, ou déjà échappé par t
}
