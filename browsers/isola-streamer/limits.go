package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
)

// limitsHandler reports the restricted-mode limits this sandbox enforces. The
// entrypoint applies the certificate check and electron-runner the site list,
// from the same environment. The backend reads this before it calls a restricted
// session ready: an image without the route does not enforce them.
func limitsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var sites []string
	if v := os.Getenv("ISOLA_ALLOWED_SITES"); v != "" {
		sites = strings.Split(v, ",")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"strict_certs":  strictCerts(),
		"allowed_sites": sites,
	})
}

func strictCerts() bool { return os.Getenv("ISOLA_STRICT_CERTS") == "1" }
