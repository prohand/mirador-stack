// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"

	installagent "mirador-stack/deploy/agent"
	installcollecteur "mirador-stack/deploy/collecteur"
)

// Services de mirador lui-même (SPEC § 448) : relancer le script
// d'installation réécrit ces fichiers sur toutes les machines, et chacune
// donnait une alerte. Le serveur a ces scripts : il connaît donc le contenu
// exact des fichiers. Même empreinte : c'est la version officielle. Le nom
// du fichier ne suffit jamais : un seul caractère changé reste signalé.

// unitesMirador : chemin → fonction du script qui écrit le fichier.
var unitesMirador = []struct {
	fichier, fonction string
	collecteur        bool
}{
	{"mirador-agent.service", "unite_agent", false},
	{"mirador-agent-root.service", "unite_root", false},
	{"mirador-agent-root.timer", "timer_root", false},
	{"mirador-agent-root.path", "chemin_root", false},
	{"mirador-agent-retour.service", "unite_retour", false},
	{"mirador-collector.service", "unite_collecteur", true},
	{"mirador-collector-retour.service", "unite_retour", true},
	{"mirador-collector-processus.service", "unite_processus", true},
	{"mirador-collector-dhcp.service", "unite_dhcp", true},
	{"mirador-collector-dhcp.timer", "timer_dhcp", true},
}

// unitesOfficielles : « chemin|empreinte », calculées une fois.
var unitesOfficielles = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, u := range unitesMirador {
		script := string(installagent.Script)
		if u.collecteur {
			script = string(installcollecteur.Script)
		}
		texte := texteUnite(script, u.fonction)
		if texte == "" {
			continue
		}
		// Mémoire permise à l'agent : 150M, ou 300M (choix du script).
		for _, x := range []string{texte, strings.Replace(texte, "\nMemoryMax=150M\n", "\nMemoryMax=300M\n", 1)} {
			h := sha256.Sum256([]byte(x))
			out["/etc/systemd/system/"+u.fichier+"|"+hex.EncodeToString(h[:8])] = true
		}
	}
	return out
})

// texteUnite : ce qu'écrit « fonction() { cat <<EOF … EOF } ». Vide si le
// texte contient une variable inconnue : le fichier reste alors signalé.
func texteUnite(script, fonction string) string {
	_, reste, ok := strings.Cut(script, "\n"+fonction+"() {\n  cat <<")
	if !ok {
		return ""
	}
	marque, reste, _ := strings.Cut(reste, "\n")
	texte, _, ok := strings.Cut(reste, "\nEOF\n")
	switch {
	case !ok:
		return ""
	case marque == "'EOF'": // recopié tel quel
	case marque == "EOF":
		texte = strings.ReplaceAll(texte, "$VARLIB", "/var/lib/mirador-agent")
		if strings.ContainsAny(texte, "$`\\") {
			return ""
		}
	default:
		return ""
	}
	return texte + "\n"
}
