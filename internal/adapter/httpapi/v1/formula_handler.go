package v1

import (
	"encoding/json"
	"net/http"

	"metaweave/internal/domain/formula"
)

type evalFormulaRequest struct {
	Expression string         `json:"expression"`
	Context    map[string]any `json:"context"`
}

type evalFormulaResponse struct {
	Result any    `json:"result"`
	Type   string `json:"type"`
}

func (h *Handler) registerFormulaRoutes() {
	h.router.HandleFunc("POST /formula/eval", h.evalFormula)
}

func (h *Handler) evalFormula(w http.ResponseWriter, r *http.Request) {
	var req evalFormulaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "invalid request body")
		return
	}
	if req.Expression == "" {
		writeError(w, http.StatusBadRequest, "invalid_input", "expression is required")
		return
	}

	node, err := formula.NewParser(req.Expression).Parse()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_expression", err.Error())
		return
	}

	ctx := formula.MapContext{}
	for k, v := range req.Context {
		ctx[k] = v
	}

	val, err := formula.NewEvaluator().Eval(node, ctx)
	if err != nil {
		writeError(w, http.StatusBadRequest, "eval_error", err.Error())
		return
	}

	resp := evalFormulaResponse{Result: val, Type: valueType(val)}
	writeJSON(w, http.StatusOK, resp)
}

func valueType(v any) string {
	switch v.(type) {
	case formula.BoolValue:
		return "boolean"
	case formula.IntValue:
		return "integer"
	case formula.DecimalValue:
		return "decimal"
	case formula.StringValue:
		return "string"
	case formula.NullValue:
		return "null"
	default:
		return "unknown"
	}
}
