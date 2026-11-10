package conn

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in       string
		typ      DBType
		host     string
		port     int
		user     string
		pass     string
		database string
	}{
		{"postgres://u:p@h:5433/d?sslmode=disable", Postgres, "h", 5433, "u", "p", "d"},
		{"postgresql://u:p@h/d", Postgres, "h", 5432, "u", "p", "d"},
		{"mysql://u:p@h:3307/d", MariaDB, "h", 3307, "u", "p", "d"},
		{"mariadb://u:p@h/d", MariaDB, "h", 3306, "u", "p", "d"},
		{"oracle://u:p@h:1522/svc", Oracle, "h", 1522, "u", "p", "svc"},
		{"u:p@tcp(h:3306)/d?charset=utf8", MariaDB, "h", 3306, "u", "p", "d"},
		{"u/p@h:1521/svc", Oracle, "h", 1521, "u", "p", "svc"},
		{"host=h port=5432 user=u password=p dbname=d", Postgres, "h", 5432, "u", "p", "d"},
		{"jdbc:oracle:thin:@h:1521:orcl", Oracle, "h", 1521, "", "", ""},
		{"jdbc:oracle:thin:@h:1522/svc", Oracle, "h", 1522, "", "", "svc"},
		{"jdbc:oracle:thin:@//h:1521/svc", Oracle, "h", 1521, "", "", "svc"},
		{"jdbc:oracle:thin:u/p@h:1521:orcl", Oracle, "h", 1521, "u", "p", ""},
		{"jdbc:postgresql://h:5433/d?user=u&password=p", Postgres, "h", 5433, "u", "p", "d"},
		{"jdbc:mysql://h/d", MariaDB, "h", 3306, "", "", "d"},
	}
	for _, tc := range cases {
		c, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		if c.Type != tc.typ || c.Host != tc.host || c.Port != tc.port || c.User != tc.user || c.Password != tc.pass || c.Database != tc.database {
			t.Errorf("%s: got %+v", tc.in, c)
		}
	}
	if _, err := Parse("foo://x"); err == nil {
		t.Error("expected error for unknown scheme")
	}
}

func TestJDBCParamsTranslated(t *testing.T) {
	c, err := Parse("jdbc:mysql://h:3306/d?useSSL=false&serverTimezone=UTC&characterEncoding=UTF-8&charset=utf8mb4")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Params) != 2 || c.Params["tls"] != "false" || c.Params["charset"] != "utf8mb4" {
		t.Fatalf("mysql params: %v", c.Params)
	}
	c, err = Parse("jdbc:postgresql://h/d?currentSchema=app&ssl=true&prepareThreshold=0&sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Params) != 2 || c.Params["search_path"] != "app" || c.Params["sslmode"] != "disable" {
		t.Fatalf("pg params: %v", c.Params)
	}
}

func TestParseJDBCOracleSID(t *testing.T) {
	c, err := Parse("jdbc:oracle:thin:@10.0.0.1:1521:db12c")
	if err != nil {
		t.Fatal(err)
	}
	c.User = "u"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if dsn := c.DriverDSN(); !strings.Contains(dsn, "SID=db12c") {
		t.Fatalf("SID missing from %s", dsn)
	}
	c, err = Parse("jdbc:oracle:thin:@(DESCRIPTION=(ADDRESS=(HOST=h)(PORT=1521))(CONNECT_DATA=(SERVICE_NAME=s)))")
	if err != nil {
		t.Fatal(err)
	}
	if c.Params["connStr"] == "" {
		t.Fatal("connStr not set")
	}
}

func TestDriverDSN(t *testing.T) {
	c, _ := Parse("mariadb://u:p@h/d")
	if got := c.DriverDSN(); !strings.HasPrefix(got, "u:p@tcp(h:3306)/d?") {
		t.Errorf("unexpected mariadb dsn %q", got)
	}
	c, _ = Parse("oracle://u:p@h/svc")
	if got := c.DriverDSN(); !strings.HasPrefix(got, "oracle://u:p@h:1521/svc") {
		t.Errorf("unexpected oracle dsn %q", got)
	}
	c, _ = Parse("postgres://u:p@h/d")
	if got := c.DriverDSN(); !strings.HasPrefix(got, "postgres://u:p@h:5432/d?") {
		t.Errorf("unexpected postgres dsn %q", got)
	}
}
