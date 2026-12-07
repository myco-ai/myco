package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func (s *Server) allowMachineDirs(w http.ResponseWriter, r *http.Request) {
	var in api.MachineDirsRequest
	if !decode(w, r, &in) {
		return
	}
	if len(in.Add) == 0 || len(in.Add) > 20 || len(in.Remove) != 0 {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "only adding 1 to 20 existing folders is supported"))
		return
	}
	b, _ := json.Marshal(api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: in.Add})
	r = r.Clone(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	s.spawnOnMachine(w, r)
}
