// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
)

// SPEC § 496 : par machine, ce qui ne sert plus, avec les commandes ; relais
// trop ancien et agent pas à jour dits à part.
func TestPagePlaceDocker(t *testing.T) {
	b, serie := bancMesures(t, "docker1", "propre", "vieux", "refus", "pod")
	place := func(m, genre string, v float64) {
		serie(v, "__name__", "mirador_docker_place", "instance", m, "genre", genre)
	}
	image := func(m, id, nom string, v float64) {
		serie(v, "__name__", "mirador_docker_image_inutile_octets", "instance", m, "id", "sha256:"+strings.Repeat(id, 64), "image", nom, "cree", "2026-03-01")
	}
	volume := func(m, nom string, v float64) {
		serie(v, "__name__", "mirador_docker_volume_inutile", "instance", m, "volume", nom, "projet", "site", "cree", "")
	}
	for _, m := range []string{"docker1", "propre", "vieux", "refus", "pod"} {
		serie(1, "__name__", "node_docker_up", "instance", m)
	}
	place("docker1", "images", 5)
	place("docker1", "images_octets", 9<<30)
	place("docker1", "images_inutiles", 45)
	place("docker1", "images_inutiles_octets", 3<<30)
	place("docker1", "cache_octets", 1<<30)
	place("docker1", "volumes_inutiles", 3)
	image("docker1", "a", "app:2", 1<<30)
	image("docker1", "b", "", 2<<30)
	image("docker1", "c", "x; reboot", 1000)
	image("docker1", "d", "partie:1", 0) // effacée depuis le relevé d'avant
	volume("docker1", "donnees", 1)
	volume("docker1", strings.Repeat("e", 64), 1)
	volume("docker1", "$(reboot)", 1)
	place("propre", "images_inutiles", 0)
	place("pod", "images_inutiles", 1)
	image("pod", "f", "localhost/outil:1", 5<<20)
	serie(1, "__name__", "mirador_conteneurs_moteur_info", "instance", "pod", "moteur", "podman")
	serie(1, "__name__", "mirador_docker_place_refusee", "instance", "refus")

	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminPlaceDocker)
	pageContient(t, corps, []string{"sudo docker image prune &amp;&amp;\nsudo docker builder prune &amp;&amp;\nsudo docker image rm app:2</pre>", "sudo docker volume rm donnees " + strings.Repeat("e", 64) + "</pre>",
		"sudo podman image rm localhost/outil:1</pre>", "4,0 Go", "01/03/2026", "42 de plus, pas montrés", "refus : le relais Docker", "--mirador --auto-update</pre>", "agent à mettre à jour : vieux", "Rien à récupérer : propre",
		`aria-current="page" href="/containers/space"`}, []string{"partie:1", "rm app:2 x", "rm $(", "incomplète"})
	if i, j := strings.Index(corps, "reste d'une mise à jour"), strings.Index(corps, "app:<wbr>2"); i < 0 || j < i {
		t.Errorf("la plus grosse d'abord : %d %d", i, j)
	}
	_, corps, _ = b.get(c, "/containers")
	pageContient(t, corps, []string{`href="/containers/space"`}, nil)
}

func TestPagePlaceDockerVide(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminPlaceDocker)
	pageContient(t, corps, []string{"Aucun relevé pour l"}, []string{"incomplète", "sudo"})
}
