package appcfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func load(t *testing.T, path string, opt Options) *Source {
	t.Helper()
	if opt.Getenv == nil {
		opt.Getenv = env(nil)
	}
	s, err := Load(path, opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSpringProperties(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "application.properties", `
# comment
spring.application.name = demo
spring.datasource.url=jdbc:mysql://db:3306/shop?useSSL=false
spring.datasource.username: app
spring.datasource.password  s3cr\=t!
`)
	s := load(t, p, Options{})
	if s.URL != "jdbc:mysql://db:3306/shop?useSSL=false" || s.User != "app" || s.Password != "s3cr=t!" {
		t.Fatalf("got %+v", s)
	}
}

func TestSpringYAMLKeepsRawScalars(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "application.yml", `
spring:
  datasource:
    hikari:
      jdbc-url: jdbc:postgresql://pg:5432/app
    username: app
    password: 0123
`)
	s := load(t, p, Options{})
	if s.URL != "jdbc:postgresql://pg:5432/app" || s.User != "app" || s.Password != "0123" {
		t.Fatalf("got %+v", s)
	}
}

func TestPlaceholdersAndEnvOverride(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "application.properties", `
db.host=10.0.0.5
spring.datasource.url=jdbc:postgresql://${db.host}:${DB_PORT:5432}/${DB_NAME}
spring.datasource.username=${DB_USER:app}
spring.datasource.password=${DB_PASS}
`)
	s := load(t, p, Options{Getenv: env(map[string]string{"DB_NAME": "orders", "SPRING_DATASOURCE_PASSWORD": "fromenv"})})
	if s.URL != "jdbc:postgresql://10.0.0.5:5432/orders" || s.User != "app" || s.Password != "fromenv" {
		t.Fatalf("got %+v", s)
	}
	// Unresolved password: note, prompt later.
	s = load(t, p, Options{Getenv: env(map[string]string{"DB_NAME": "orders"})})
	if s.Password != "" || len(s.Notes) != 1 {
		t.Fatalf("got %+v", s)
	}
	// Unresolved URL: error.
	if _, err := Load(p, Options{Getenv: env(nil)}); err == nil || !strings.Contains(err.Error(), "DB_NAME") {
		t.Fatalf("want DB_NAME error, got %v", err)
	}
}

func TestYAMLProfiles(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "application.yml", `
spring:
  profiles:
    active: dev
  datasource:
    url: jdbc:mysql://prod/db
    username: prod
---
spring:
  config:
    activate:
      on-profile: dev
  datasource:
    url: jdbc:mysql://dev/db
`)
	write(t, d, "application-test.properties", "spring.datasource.url=jdbc:mysql://test/db\n")
	if s := load(t, p, Options{}); s.URL != "jdbc:mysql://dev/db" || s.User != "prod" {
		t.Fatalf("dev: %+v", s)
	}
	if s := load(t, p, Options{Profiles: []string{"test"}}); s.URL != "jdbc:mysql://test/db" {
		t.Fatalf("test: %+v", s)
	}
	if s := load(t, p, Options{Getenv: env(map[string]string{"SPRING_PROFILES_ACTIVE": "prod"})}); s.URL != "jdbc:mysql://prod/db" {
		t.Fatalf("prod: %+v", s)
	}
}

func TestMultipleDatasources(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "application.properties", `
app.datasource.main.jdbc-url=jdbc:postgresql://a/main
app.datasource.main.username=m
app.datasource.report.jdbc-url=jdbc:oracle:thin:@b:1521/REP
app.datasource.report.username=r
spring.data.redis.url=redis://cache:6379
spring.datasource.username=main
spring.datasource.password=pw
spring.flyway.url=jdbc:postgresql://a/main
`)
	if _, err := Load(p, Options{Getenv: env(nil)}); err == nil || !strings.Contains(err.Error(), "#") {
		t.Fatalf("want ambiguity error, got %v", err)
	}
	s := load(t, p+"#report", Options{})
	if s.URL != "jdbc:oracle:thin:@b:1521/REP" || s.User != "r" {
		t.Fatalf("got %+v", s)
	}
	s = load(t, p+"#flyway", Options{})
	if s.User != "main" || s.Password != "pw" {
		t.Fatalf("flyway: %+v", s)
	}
}

func TestHibernateXMLAndPersistence(t *testing.T) {
	d := t.TempDir()
	p := write(t, d, "hibernate.cfg.xml", `<?xml version="1.0"?>
<!DOCTYPE hibernate-configuration PUBLIC "-//Hibernate/Hibernate Configuration DTD 3.0//EN" "http://www.hibernate.org/dtd/hibernate-configuration-3.0.dtd">
<hibernate-configuration><session-factory>
  <property name="connection.url">jdbc:oracle:thin:@ora:1521:ORCL</property>
  <property name="hibernate.connection.username">scott</property>
  <property name="connection.password">tiger</property>
</session-factory></hibernate-configuration>`)
	s := load(t, p, Options{})
	if s.URL != "jdbc:oracle:thin:@ora:1521:ORCL" || s.User != "scott" || s.Password != "tiger" {
		t.Fatalf("cfg.xml: %+v", s)
	}
	p = write(t, d, "META-INF/persistence.xml", `<persistence><persistence-unit name="u"><properties>
  <property name="jakarta.persistence.jdbc.url" value="jdbc:mariadb://m/db"/>
  <property name="jakarta.persistence.jdbc.user" value="u"/>
  <property name="jakarta.persistence.jdbc.password" value="ENC(abc)"/>
</properties></persistence-unit></persistence>`)
	s = load(t, p, Options{})
	if s.URL != "jdbc:mariadb://m/db" || s.User != "u" || s.Password != "" || len(s.Notes) != 1 {
		t.Fatalf("persistence.xml: %+v", s)
	}
}

func TestDirectorySearchAndR2DBC(t *testing.T) {
	d := t.TempDir()
	write(t, d, "src/main/resources/application.yaml", `
spring:
  r2dbc:
    url: r2dbc:pool:postgresql://pg/app
    username: x
`)
	if !IsConfigPath(d) {
		t.Fatal("directory not recognised")
	}
	s := load(t, d, Options{})
	if s.URL != "postgresql://pg/app" || s.User != "x" {
		t.Fatalf("got %+v", s)
	}
	if IsConfigPath("postgres://u:p@h/db") {
		t.Fatal("DSN taken for a config path")
	}
}
