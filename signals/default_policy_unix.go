//go:build unix

package signals

func fulmenDefaultSubscriptions() []string {
	return []string{"int", "term", "hup"}
}
