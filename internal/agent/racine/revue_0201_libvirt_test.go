// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"path/filepath"
	"testing"
)

// VM lancée sans définition : libvirt la range dans <domstatus>.
func TestLibvirtTransitoireEnMarche(t *testing.T) {
	dossiersHV(t)
	ecrireHV(t, filepath.Join(dossierLibvirtRun, "essai.xml"), `<!-- WARNING: THIS IS AN AUTO-GENERATED FILE. -->
<domstatus state='running' reason='booted' pid='1234'>
  <monitor path='/var/lib/libvirt/qemu/domain-1-essai/monitor.sock' type='unix'/>
  <domain type='kvm' id='1'><name>essai</name><memory unit='KiB'>1048576</memory><vcpu>2</vcpu></domain>
</domstatus>`)
	l, err := lireLibvirt()
	if err != nil || len(l) != 1 || l[0].Nom != "essai" || !l[0].EnMarche || l[0].Coeurs != 2 || l[0].MemoireMax != 1<<30 {
		t.Errorf("VM transitoire : %+v %v", l, err)
	}
}
