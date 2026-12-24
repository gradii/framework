package core

// Expression is a raw SQL fragment. The grammar emits Value verbatim and records no binding for it.
//
// Mirrors Illuminate\Database\Query\Expression.
type Expression struct {
	Value   string
	Unbound bool
}

// Raw creates a raw SQL expression with no deferred builder bindings.
func Raw(value string) Expression { return Expression{Value: value, Unbound: true} }

// IsUnboundExpression reports whether value is an Expression created without deferred bindings.
func IsUnboundExpression(value any) bool {
	switch v := value.(type) {
	case Expression:
		return v.Unbound
	case *Expression:
		return v != nil && v.Unbound
	default:
		return false
	}
}

// GetValue returns the raw SQL. Mirrors Expression::getValue().
func (e Expression) GetValue() string { return e.Value }

// IsExpression reports whether value is a raw SQL expression. Mirrors Grammar::isExpression().
func IsExpression(value any) bool {
	switch value.(type) {
	case Expression, *Expression:
		return true
	default:
		return false
	}
}

// ExpressionValue returns the raw SQL of an expression, or "" when value is not one.
func ExpressionValue(value any) string {
	switch v := value.(type) {
	case Expression:
		return v.Value
	case *Expression:
		if v != nil {
			return v.Value
		}
	}
	return ""
}
