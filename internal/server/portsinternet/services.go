// SPDX-License-Identifier: GPL-3.0-or-later

package portsinternet

// Service : ce qui répond d'habitude sur un port. Danger : « erreur » (rien à
// faire sur Internet), « attention » (page ou accès d'administration), vide.
type Service struct{ Nom, Danger string }

const (
	grave      = "erreur"
	surveiller = "attention"
)

var services = map[int]Service{
	21: {"FTP", surveiller}, 22: {"SSH", ""}, 23: {"Telnet", grave}, 25: {"SMTP", ""}, 53: {"DNS", ""}, 80: {"HTTP", ""}, 110: {"POP3", ""},
	111: {"rpcbind", grave}, 135: {"RPC Windows", grave}, 139: {"NetBIOS", grave}, 143: {"IMAP", ""}, 389: {"LDAP", grave}, 443: {"HTTPS", ""},
	445: {"Partage Windows (SMB)", grave}, 465: {"SMTPS", ""}, 512: {"rexec", grave}, 513: {"rlogin", grave}, 514: {"rsh", grave},
	587: {"SMTP", ""}, 631: {"Impression (CUPS)", grave}, 853: {"DNS chiffré", ""}, 873: {"rsync", grave}, 993: {"IMAPS", ""}, 995: {"POP3S", ""},
	1433: {"SQL Server", grave}, 1521: {"Oracle", grave}, 1883: {"MQTT", grave}, 2049: {"NFS", grave}, 2375: {"Docker (sans mot de passe)", grave},
	2376: {"Docker", surveiller}, 2379: {"etcd", grave}, 3000: {"Grafana", surveiller}, 3128: {"Proxy", grave}, 3306: {"MySQL / MariaDB", grave},
	3389: {"Bureau à distance (RDP)", grave}, 5000: {"DSM (Synology)", surveiller}, 5001: {"DSM (Synology)", surveiller},
	5432: {"PostgreSQL", grave}, 5672: {"RabbitMQ", grave}, 5900: {"VNC", grave}, 5984: {"CouchDB", grave}, 5985: {"WinRM", grave}, 5986: {"WinRM", grave},
	6379: {"Redis", grave}, 6443: {"Kubernetes", surveiller}, 8006: {"Proxmox VE", surveiller}, 8007: {"Proxmox Backup Server", surveiller},
	8080: {"HTTP", ""}, 8086: {"InfluxDB", grave}, 8123: {"Home Assistant", surveiller}, 8291: {"MikroTik (WinBox)", surveiller}, 8443: {"HTTPS", ""},
	9000: {"Portainer", surveiller}, 9090: {"Prometheus, Cockpit", surveiller}, 9100: {"node_exporter", grave}, 9200: {"Elasticsearch", grave},
	9443: {"Portainer", surveiller}, 10000: {"Webmin", surveiller}, 10250: {"Kubernetes (kubelet)", grave}, 11211: {"Memcached", grave},
	15672: {"RabbitMQ", surveiller}, 27017: {"MongoDB", grave},
}

// ServiceDe : vide si inconnu.
func ServiceDe(port int) Service { return services[port] }

// portsConnus : toujours essayés, en plus de ceux que les machines annoncent.
var portsConnus = func() []int {
	out := []int{81, 88, 119, 179, 222, 427, 444, 515, 548, 554, 636, 902, 990, 1080, 1194, 1701, 1723, 2000, 2022, 2082, 2083, 2086, 2087, 2222, 2380, 2525,
		3001, 3268, 3690, 4000, 4040, 4190, 4243, 4369, 4443, 4444, 4848, 5060, 5061, 5222, 5269, 5357, 5555, 5601, 5601, 5666, 5901, 5938, 6000, 6001, 6667,
		7000, 7001, 7070, 7443, 7474, 7547, 7777, 8000, 8001, 8008, 8009, 8010, 8081, 8082, 8083, 8088, 8089, 8096, 8181, 8200, 8222, 8333, 8384, 8444, 8500,
		8800, 8834, 8880, 8888, 8920, 9001, 9080, 9091, 9092, 9093, 9117, 9300, 9392, 9418, 9999, 10050, 10051, 10443, 12201, 16010, 19999, 25565, 27018,
		32400, 32764, 49152, 50000, 50070, 51413, 61616}
	for p := range services {
		out = append(out, p)
	}
	return triSansDoublon(out)
}()
