package schema

import (
	"reflect"
	"testing"
)

func sourceTestSchema() *Schema {
	return &Schema{Tables: []Table{
		{Name: "audit_logs", Columns: []Column{{Name: "id"}, {Name: "entity_type"}, {Name: "user_id"}}},
		{Name: "users", Columns: []Column{{Name: "id"}, {Name: "name"}}},
	}}
}

func TestColumnSources(t *testing.T) {
	s := sourceTestSchema()
	tests := []struct {
		name string
		stmt string
		cols []string
		want []string // "table.column" or "" when unknown
	}{
		{
			name: "single table unqualified",
			stmt: "select entity_type from audit_logs",
			cols: []string{"entity_type"},
			want: []string{"audit_logs.entity_type"},
		},
		{
			name: "alias and AS alias",
			stmt: "SELECT a.entity_type, a.id AS log_id FROM audit_logs a",
			cols: []string{"entity_type", "log_id"},
			want: []string{"audit_logs.entity_type", "audit_logs.id"},
		},
		{
			name: "join resolves qualified and unqualified columns",
			stmt: "select u.name, entity_type from audit_logs l join users u on u.id = l.user_id",
			cols: []string{"name", "entity_type"},
			want: []string{"users.name", "audit_logs.entity_type"},
		},
		{
			name: "expression has no source",
			stmt: "select count(*), entity_type from audit_logs",
			cols: []string{"count", "entity_type"},
			want: []string{"", "audit_logs.entity_type"},
		},
		{
			name: "star expands in FROM order",
			stmt: "select * from audit_logs",
			cols: []string{"id", "entity_type", "user_id"},
			want: []string{"audit_logs.id", "audit_logs.entity_type", "audit_logs.user_id"},
		},
		{
			name: "alias star in join",
			stmt: "select u.*, l.entity_type from audit_logs l, users u",
			cols: []string{"id", "name", "entity_type"},
			want: []string{"users.id", "users.name", "audit_logs.entity_type"},
		},
		{
			name: "ambiguous unqualified column stays unknown",
			stmt: "select id from audit_logs, users",
			cols: []string{"id"},
			want: []string{""},
		},
		{
			name: "stale schema (column count mismatch) gives no sources",
			stmt: "select * from audit_logs",
			cols: []string{"id"},
			want: []string{""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srcs := ColumnSources(tt.stmt, tt.cols, s)
			got := make([]string, len(srcs))
			for i, src := range srcs {
				got[i] = src.Qualified("")
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestColumnSourcesNilSchema(t *testing.T) {
	srcs := ColumnSources("select id from x", []string{"id"}, nil)
	if len(srcs) != 1 || srcs[0].Table != "" {
		t.Fatalf("got %+v", srcs)
	}
}
