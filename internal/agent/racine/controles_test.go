// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func reponses(l []Controle) (bons, mauvais []string) {
	for _, c := range l {
		if c.Bon {
			bons = append(bons, c.ID)
		} else {
			mauvais = append(mauvais, c.ID+"="+c.Detail)
		}
	}
	return bons, mauvais
}

func TestControlesBons(t *testing.T) {
	enRoot(t)
	r := t.TempDir()
	poser(t, r, map[string]string{
		"/proc/sys/kernel/randomize_va_space": "2\n", "/proc/sys/kernel/kptr_restrict": "1", "/proc/sys/kernel/dmesg_restrict": "1",
		"/proc/sys/fs/protected_symlinks": "1", "/proc/sys/fs/protected_hardlinks": "1", "/proc/sys/fs/suid_dumpable": "2",
		"/proc/sys/kernel/unprivileged_bpf_disabled": "2", "/sys/module/apparmor/parameters/enabled": "Y\n",
		"/proc/sys/net/ipv4/conf/all/accept_redirects": "0", "/proc/sys/net/ipv4/conf/all/accept_source_route": "0",
		"/proc/sys/net/ipv4/conf/all/rp_filter": "0", "/proc/sys/net/ipv4/conf/default/rp_filter": "2", "/proc/sys/net/ipv4/tcp_syncookies": "1",
		"/etc/passwd":   "root:x:0:0::/root:/bin/bash\nweb:x:33:33::/var/www:/usr/sbin/nologin\nalice:x:1000:1000::/home/alice:/bin/bash\n",
		"/etc/shadow":   "root:!:1::::::\nweb::1::::::\nalice:$y$j9T$x:1::::::\n",
		"/root/.bashrc": "", "/home/alice/.ssh/authorized_keys": "",
		"/etc/ssh/ssh_host_ed25519_key": "", "/etc/crontab": "", "/usr/bin/ls": "",
		"/etc/apt/apt.conf.d/20auto-upgrades": "APT::Periodic::Update-Package-Lists \"1\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n",
		"/usr/bin/unattended-upgrade":         "", "/etc/apt/sources.list.d/a.sources": "Types: deb\nSigned-By: /x\n",
		"/var/log/syslog": "x", "/etc/exports": "# rien\n/srv/a 10.0.0.0/24(rw,sync)\n/srv/z \\\n  10.0.0.5(rw) \\\n  10.0.0.6(ro)\n", "/etc/samba/smb.conf": "[global]\n server min protocol = SMB2\n",
		"/run/docker.sock": "",
	})
	for _, d := range []string{"/proc/1/root/tmp"} {
		if err := os.MkdirAll(r+d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(r+d, 0o777|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
	}
	bons, mauvais := reponses(controler(r, &Securite{SSHD: map[string]string{"mot_de_passe": "oui"}}, &Traces{noms: map[string]bool{"fail2ban-server": true}}))
	if len(mauvais) > 0 || len(bons) != 25 {
		t.Errorf("%d bons %v\nmauvais : %v", len(bons), bons, mauvais)
	}
}

func TestControlesMauvais(t *testing.T) {
	enRoot(t)
	r := t.TempDir()
	poser(t, r, map[string]string{
		"/proc/sys/kernel/randomize_va_space": "0", "/proc/sys/kernel/kptr_restrict": "0", "/proc/sys/kernel/dmesg_restrict": "0",
		"/proc/sys/net/ipv4/conf/all/rp_filter": "0",
		"/etc/passwd":                           "root:x:0:0::/root:/bin/bash\nalice:x:1000:1000::/home/alice:/bin/bash\nbob:x:1001:1000::/home/bob:/bin/bash\n",
		"/etc/shadow":                           "root:$1$abc$x:1::::::\nalice::1::::::\nbob:!abJnggxhB/yWI:1::::::\n",
		"/home/alice/.ssh/id":                   "", "/usr/local/bin/outil": "",
		"/etc/apt/apt.conf.d/20auto-upgrades": "APT::Periodic::Unattended-Upgrade \"1\";\n",
		"/etc/apt/apt.conf.d/99":              "APT::Periodic::Unattended-Upgrade \"0\";\n",
		"/etc/apt/sources.list":               "deb [arch=amd64 trusted=yes] http://x ./\n# deb [trusted=yes] http://y ./\n",
		"/etc/exports":                        "/srv/a *(rw)\n/srv/b 10.0.0.1(rw,no_root_squash)\n/srv/c 10.0.0.2(ro)\n/srv/d (rw)\n/srv/e 0.0.0.0/0(ro)\n/srv/f \\\n *(rw)\n",
		"/etc/samba/smb.conf":                 "[global]\nserver  min protocol = nt1\n",
		"/etc/systemd/journald.conf":          "#Storage=persistent\n", "/run/docker.sock": "",
	})
	for f, m := range map[string]os.FileMode{"/etc/shadow": 0o644, "/etc/passwd": 0o666, "/usr/local/bin/outil": 0o777, "/home/alice/.ssh": 0o770, "/run/docker.sock": 0o666} {
		if err := os.Chmod(r+f, m); err != nil {
			t.Fatal(err)
		}
	}
	_, m := reponses(controler(r, &Securite{SSHD: map[string]string{"mot_de_passe": "oui"}}, &Traces{noms: map[string]bool{"sshd": true}}))
	attendu := []string{"noyau-memoire=kernel.randomize_va_space=0", "noyau-secrets=kernel.kptr_restrict=0, kernel.dmesg_restrict=0", "confinement=",
		"reseau-usurpation=net.ipv4.conf.all.rp_filter=0", "comptes-sans-mdp=alice", "comptes-mdp-faible=root, bob", "droits-shadow=/etc/shadow",
		"droits-comptes=/etc/passwd", "droits-programmes=/usr/local/bin/outil", "droits-personnels=/home/alice/.ssh", "maj-auto=",
		"depots=/etc/apt/sources.list", "essais-ssh=", "logs-gardes=", "socket-docker=/run/docker.sock", "partage-nfs=/srv/a, /srv/b, /srv/d, … (5)",
		"partage-smb1=server min protocol = NT1"}
	if !slices.Equal(m, attendu) {
		t.Errorf("obtenu :\n%s", strings.Join(m, "\n"))
	}
}

// Dans un conteneur LXC : pas de réglage du noyau. Machine vide, Proxmox : rien
// n'est inventé.
func TestControlesSansObjet(t *testing.T) {
	enRoot(t)
	r := t.TempDir()
	poser(t, r, map[string]string{"/run/systemd/container": "lxc", "/proc/sys/kernel/randomize_va_space": "0", "/usr/bin/pveversion": "", "/etc/apt/apt.conf.d/x": ""})
	if _, m := reponses(controler(r, &Securite{}, nil)); fmt.Sprint(m) != "[logs-gardes=]" {
		t.Errorf("mauvais : %v", m)
	}
	// Fedora : dépôt sans signature, seulement s'il est actif.
	r = t.TempDir()
	poser(t, r, map[string]string{"/run/systemd/container": "lxc", "/etc/dnf/dnf.conf": "", "/etc/yum.repos.d/a.repo": "[a]\ngpgcheck=0\nenabled = 0\n[b]\nenabled=1\n",
		"/etc/yum.repos.d/b.repo": "[c]\ngpgcheck = 0\n", "/var/log/journal/x": ""})
	if _, m := reponses(controler(r, nil, nil)); !slices.Equal(m, []string{"maj-auto=", "depots=/etc/yum.repos.d/b.repo"}) {
		t.Errorf("Fedora : %v", m)
	}
	b := &bilan{}
	if b.noter("x", "a", "b", "c", "d"); b.liste[0].Detail != "a, b, c, … (4)" {
		t.Errorf("détail long : %q", b.liste[0].Detail)
	}
}
