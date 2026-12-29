package jql

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	// DirectionAscending is an ascending sort order.
	DirectionAscending = "ASC"
	// DirectionDescending is a descending sort order.
	DirectionDescending = "DESC"
)

// GroupFunc groups AND and OR operators.
type GroupFunc func()

// JQL is a jira query language constructor.
type JQL struct {
	project string
	filters []string
	orderBy string
}

// NewJQL initializes jql query builder.
func NewJQL(project string) *JQL {
	return &JQL{
		project: project,
		filters: []string{fmt.Sprintf("project=%q", project)},
	}
}

// History search through user issue history.
func (j *JQL) History() *JQL {
	j.filters = append(j.filters, "issue IN issueHistory()")
	return j
}

// Watching search through watched issues.
func (j *JQL) Watching() *JQL {
	j.filters = append(j.filters, "issue IN watchedIssues()")
	return j
}

// FilterBy filters with a given field.
//
// If the value is `x`, it construct the query with IS EMPTY operator, uses equals otherwise.
func (j *JQL) FilterBy(field, value string) *JQL {
	if field != "" && value != "" {
		var q string

		switch {
		case value == "x":
			q = fmt.Sprintf("%s IS EMPTY", field)
		case value[0] == '~':
			value = value[1:]
			if value == "x" {
				q = fmt.Sprintf("%s IS NOT EMPTY", field)
			} else {
				q = fmt.Sprintf("%s!=%q", field, strings.TrimLeft(value, " "))
			}
		default:
			q = fmt.Sprintf("%s=%q", field, value)
		}

		j.filters = append(j.filters, q)
	}
	return j
}

// Gt is a greater than filter.
func (j *JQL) Gt(field, value string, wrap bool) *JQL {
	if field != "" && value != "" {
		var q string

		if wrap {
			q = fmt.Sprintf("%s>%q", field, value)
		} else {
			q = fmt.Sprintf("%s>%s", field, value)
		}

		j.filters = append(j.filters, q)
	}
	return j
}

// Gte is a greater than and equals filter.
func (j *JQL) Gte(field, value string, wrap bool) *JQL {
	if field != "" && value != "" {
		var q string

		if wrap {
			q = fmt.Sprintf("%s>=%q", field, value)
		} else {
			q = fmt.Sprintf("%s>=%s", field, value)
		}

		j.filters = append(j.filters, q)
	}
	return j
}

// Lt is a less than filter.
func (j *JQL) Lt(field, value string, wrap bool) *JQL {
	if field != "" && value != "" {
		var q string

		if wrap {
			q = fmt.Sprintf("%s<%q", field, value)
		} else {
			q = fmt.Sprintf("%s<%s", field, value)
		}

		j.filters = append(j.filters, q)
	}
	return j
}

// In constructs a query with IN clause.
func (j *JQL) In(field string, value ...string) *JQL {
	n := len(value)
	if field != "" && n > 0 {
		var q strings.Builder

		fmt.Fprintf(&q, "%s IN (", field)
		for i, v := range value {
			fmt.Fprintf(&q, "%q", v)
			if i != n-1 {
				q.WriteString(", ")
			}
		}
		q.WriteString(")")

		j.filters = append(j.filters, q.String())
	}
	return j
}

// NotIn constructs a query with NOT IN clause.
func (j *JQL) NotIn(field string, value ...string) *JQL {
	n := len(value)
	if field != "" && n > 0 {
		var q strings.Builder

		fmt.Fprintf(&q, "%s NOT IN (", field)
		for i, v := range value {
			fmt.Fprintf(&q, "%q", v)
			if i != n-1 {
				q.WriteString(", ")
			}
		}
		q.WriteString(")")

		j.filters = append(j.filters, q.String())
	}
	return j
}

// OrderBy orders the output in given direction.
func (j *JQL) OrderBy(field, dir string) *JQL {
	j.orderBy = fmt.Sprintf("ORDER BY %s %s", field, dir)
	return j
}

// And combines filter with AND operator.
func (j *JQL) And(fn GroupFunc) *JQL {
	fn()
	j.mergeFilters("AND")
	return j
}

// Or combine filters with OR operator.
func (j *JQL) Or(fn GroupFunc) *JQL {
	fn()
	j.mergeFilters("OR")
	return j
}

// Raw sets the passed JQL query along with project context.
//
// The query is wrapped in parentheses since AND binds tighter than OR in JQL.
func (j *JQL) Raw(q string) *JQL {
	q = strings.TrimSpace(q)
	if q == "" {
		return j
	}
	if hasProjectFilter(q) {
		j.filters = j.filters[1:]
	}
	j.filters = append(j.filters, "("+q+")")
	return j
}

// String returns the constructed query.
func (j *JQL) String() string {
	return j.compile()
}

func (j *JQL) mergeFilters(separator string) {
	fLen := len(j.filters)

	var qs strings.Builder

	for i, filter := range j.filters {
		qs.WriteString(filter)

		if i != fLen-1 {
			fmt.Fprintf(&qs, " %s ", separator)
		}
	}

	s := qs.String()

	if s != "" {
		j.filters = nil
		j.filters = append(j.filters, qs.String())
	}
}

func (j *JQL) compile() string {
	q := strings.Join(j.filters, " ")
	if j.orderBy != "" {
		q += " " + j.orderBy
	}

	return q
}

var projectFilterRe = regexp.MustCompile(`(?i)(?:^|[\s(!&|])project(?:\s*(?:!=|=)|\s+(?:in|not\s+in|is)\b)`)

func hasProjectFilter(str string) bool {
	return projectFilterRe.MatchString(stripQuotedStrings(str))
}

func isBoundaryByte(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r', '\f', '(', '!', '&', '|':
		return true
	}

	return false
}

// isClauseStart reports whether the text emitted so far ends at the start of a
// clause, either at a boundary byte or right after an AND, OR or NOT keyword.
func isClauseStart(prefix string) bool {
	if len(prefix) == 0 || isBoundaryByte(prefix[len(prefix)-1]) {
		return true
	}

	for _, kw := range []string{"and", "or", "not"} {
		if len(prefix) < len(kw) || !strings.EqualFold(prefix[len(prefix)-len(kw):], kw) {
			continue
		}
		before := len(prefix) - len(kw)
		if before == 0 || isBoundaryByte(prefix[before-1]) || prefix[before-1] == ')' {
			return true
		}
	}

	return false
}

// stripQuotedStrings replaces quoted string literals with a space, except a
// quoted "project" field name at the start of a clause, which is kept.
func stripQuotedStrings(s string) string {
	if !strings.ContainsAny(s, `"'`) {
		return s
	}

	var (
		b          strings.Builder
		quote      byte
		quoteStart int
		escaped    bool
	)
	b.Grow(len(s))

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
				if strings.EqualFold(s[quoteStart+1:i], "project") && isClauseStart(b.String()) {
					b.WriteString(" project")
				} else {
					b.WriteByte(' ')
				}
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			quoteStart = i
			continue
		}
		b.WriteByte(ch)
	}

	return b.String()
}
