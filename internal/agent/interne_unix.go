// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package agent

import "syscall"

// rss lit la mémoire résidente dans /proc/self/statm (2e champ, en pages).
// Faux si la lecture échoue (FreeBSD sans procfs Linux, fichier
// illisible) : revue du 16/12, SPEC § 230.3, rien n'est alors envoyé (avant :
// une mémoire de 0 octet, fausse, sur les graphiques).
func (i *interne) rss() (float64, bool) {
	fd, err := syscall.Open(i.statm, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, false
	}
	defer syscall.Close(fd)
	buf := i.lect[:cap(i.lect)]
	n, err := syscall.Read(fd, buf)
	if err != nil || n <= 0 {
		return 0, false
	}
	buf = buf[:n]
	// Saute le premier champ (taille totale).
	j := 0
	for j < len(buf) && buf[j] != ' ' {
		j++
	}
	j++
	var pages float64
	chiffres := 0
	for ; j < len(buf) && buf[j] >= '0' && buf[j] <= '9'; j++ {
		pages = pages*10 + float64(buf[j]-'0')
		chiffres++
	}
	if chiffres == 0 {
		return 0, false // contenu inattendu
	}
	return pages * i.page, true
}

// consommation : temps CPU (s) et pic de mémoire résidente (octets) de l'agent.
func consommation() (cpu, pic float64, ok bool) {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0, 0, false
	}
	cpu = float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
	return cpu, float64(ru.Maxrss) * 1024, true
}
