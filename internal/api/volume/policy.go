package volume

import (
	"net/http"
)

func writePolicyRefusal(w http.ResponseWriter, rule string) {
	writeFault(w, http.StatusForbidden, "forbidden", "Policy doesn't allow "+rule+" to be performed.")
}
