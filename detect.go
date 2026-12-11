package main

import (
	"path"
	"regexp"
	"sort"
	"strings"
)

// A rule recognises a library, SDK or service from dependency names and import lines.
type rule struct {
	Name     string
	Category string
	Needles  []string
	re       *regexp.Regexp
}

const (
	catPayments   = "Payments"
	catComms      = "Messaging & email"
	catCloud      = "Cloud platform"
	catAI         = "AI / ML"
	catAuth       = "Authentication"
	catMonitoring = "Monitoring & analytics"
	catSaaS       = "Third-party API"
	catDatabase   = "Database"
	catQueue      = "Queue / streaming"
	catORM        = "ORM"
	catFramework  = "Framework"
)

// External services are reported separately from the building blocks below them.
var serviceCategories = map[string]bool{
	catPayments: true, catComms: true, catCloud: true, catAI: true, catAuth: true, catMonitoring: true, catSaaS: true,
}

var rules = []*rule{
	{Name: "Stripe", Category: catPayments, Needles: []string{"stripe"}},
	{Name: "PayPal", Category: catPayments, Needles: []string{"paypal", "paypalrestsdk", "@paypal"}},
	{Name: "Razorpay", Category: catPayments, Needles: []string{"razorpay"}},
	{Name: "Braintree", Category: catPayments, Needles: []string{"braintree"}},
	{Name: "Adyen", Category: catPayments, Needles: []string{"adyen", "@adyen"}},
	{Name: "Square", Category: catPayments, Needles: []string{"squareup", "square"}},
	{Name: "Plaid", Category: catPayments, Needles: []string{"plaid"}},
	{Name: "Twilio", Category: catComms, Needles: []string{"twilio"}},
	{Name: "SendGrid", Category: catComms, Needles: []string{"sendgrid", "@sendgrid"}},
	{Name: "Mailgun", Category: catComms, Needles: []string{"mailgun", "mailgun.js"}},
	{Name: "Postmark", Category: catComms, Needles: []string{"postmark"}},
	{Name: "Slack", Category: catComms, Needles: []string{"slack_sdk", "@slack", "slack-go", "slackclient", "slack-sdk"}},
	{Name: "Pusher", Category: catComms, Needles: []string{"pusher", "pusher-js"}},
	{Name: "AWS", Category: catCloud, Needles: []string{"boto3", "botocore", "aws-sdk", "@aws-sdk", "aws-sdk-go", "aws-sdk-go-v2", "awssdk", "aws-cdk-lib", "software.amazon.awssdk"}},
	{Name: "Google Cloud", Category: catCloud, Needles: []string{"@google-cloud", "google-cloud", "cloud.google.com/go", "google.cloud", "googleapis", "google-api-python-client"}},
	{Name: "Azure", Category: catCloud, Needles: []string{"@azure", "azure", "azure-sdk-for-go", "com.azure"}},
	{Name: "Firebase", Category: catCloud, Needles: []string{"firebase", "firebase-admin", "firebase_admin"}},
	{Name: "Supabase", Category: catCloud, Needles: []string{"supabase", "@supabase"}},
	{Name: "Cloudinary", Category: catCloud, Needles: []string{"cloudinary"}},
	{Name: "OpenAI", Category: catAI, Needles: []string{"openai"}},
	{Name: "Anthropic", Category: catAI, Needles: []string{"anthropic", "@anthropic-ai"}},
	{Name: "Google Gemini", Category: catAI, Needles: []string{"google-generativeai", "@google/generative-ai", "google-genai", "@google/genai", "google.generativeai"}},
	{Name: "Hugging Face", Category: catAI, Needles: []string{"transformers", "huggingface_hub", "@huggingface"}},
	{Name: "LangChain", Category: catAI, Needles: []string{"langchain", "@langchain"}},
	{Name: "Cohere", Category: catAI, Needles: []string{"cohere"}},
	{Name: "Pinecone", Category: catAI, Needles: []string{"pinecone", "pinecone-client", "@pinecone-database"}},
	{Name: "PyTorch", Category: catAI, Needles: []string{"torch", "pytorch"}},
	{Name: "TensorFlow", Category: catAI, Needles: []string{"tensorflow", "@tensorflow"}},
	{Name: "scikit-learn", Category: catAI, Needles: []string{"sklearn", "scikit-learn"}},
	{Name: "Auth0", Category: catAuth, Needles: []string{"auth0", "@auth0"}},
	{Name: "Okta", Category: catAuth, Needles: []string{"okta", "@okta"}},
	{Name: "Clerk", Category: catAuth, Needles: []string{"@clerk"}},
	{Name: "Keycloak", Category: catAuth, Needles: []string{"keycloak", "keycloak-js"}},
	{Name: "Sentry", Category: catMonitoring, Needles: []string{"sentry", "@sentry", "sentry-sdk", "sentry_sdk", "sentry-go"}},
	{Name: "Datadog", Category: catMonitoring, Needles: []string{"datadog", "dd-trace", "ddtrace", "@datadog"}},
	{Name: "New Relic", Category: catMonitoring, Needles: []string{"newrelic"}},
	{Name: "Segment", Category: catMonitoring, Needles: []string{"analytics-node", "@segment", "analytics-python"}},
	{Name: "Mixpanel", Category: catMonitoring, Needles: []string{"mixpanel", "mixpanel-browser"}},
	{Name: "Amplitude", Category: catMonitoring, Needles: []string{"@amplitude", "amplitude"}},
	{Name: "PostHog", Category: catMonitoring, Needles: []string{"posthog", "posthog-js"}},
	{Name: "Google Analytics", Category: catMonitoring, Needles: []string{"react-ga", "react-ga4", "gtag"}},
	{Name: "OpenTelemetry", Category: catMonitoring, Needles: []string{"opentelemetry", "@opentelemetry", "go.opentelemetry.io"}},
	{Name: "Prometheus", Category: catMonitoring, Needles: []string{"prometheus", "prom-client", "prometheus_client"}},
	{Name: "GitHub API", Category: catSaaS, Needles: []string{"octokit", "@octokit", "pygithub", "go-github"}},
	{Name: "Shopify", Category: catSaaS, Needles: []string{"shopify", "@shopify", "shopifyapi"}},
	{Name: "HubSpot", Category: catSaaS, Needles: []string{"hubspot", "@hubspot"}},
	{Name: "Salesforce", Category: catSaaS, Needles: []string{"jsforce", "simple-salesforce", "salesforce"}},
	{Name: "Zendesk", Category: catSaaS, Needles: []string{"zendesk", "node-zendesk"}},
	{Name: "Intercom", Category: catSaaS, Needles: []string{"intercom-client", "@intercom"}},
	{Name: "Algolia", Category: catSaaS, Needles: []string{"algoliasearch", "algolia"}},
	{Name: "Mapbox", Category: catSaaS, Needles: []string{"mapbox", "@mapbox", "mapbox-gl"}},
	{Name: "Google Maps", Category: catSaaS, Needles: []string{"@googlemaps", "googlemaps", "@react-google-maps"}},
	{Name: "Contentful", Category: catSaaS, Needles: []string{"contentful"}},
	{Name: "PostgreSQL", Category: catDatabase, Needles: []string{"pg", "psycopg2", "psycopg2-binary", "psycopg", "asyncpg", "pgx", "lib/pq", "postgres", "postgresql", "npgsql"}},
	{Name: "MySQL", Category: catDatabase, Needles: []string{"mysql", "mysql2", "pymysql", "mysqlclient", "go-sql-driver/mysql", "mysql-connector-python"}},
	{Name: "SQLite", Category: catDatabase, Needles: []string{"sqlite3", "sqlite", "better-sqlite3", "go-sqlite3"}},
	{Name: "MongoDB", Category: catDatabase, Needles: []string{"mongodb", "mongoose", "pymongo", "motor", "mongo-driver"}},
	{Name: "Redis", Category: catDatabase, Needles: []string{"redis", "ioredis", "go-redis", "jedis", "lettuce"}},
	{Name: "Elasticsearch / OpenSearch", Category: catDatabase, Needles: []string{"elasticsearch", "@elastic", "go-elasticsearch", "opensearch", "@opensearch-project"}},
	{Name: "DynamoDB", Category: catDatabase, Needles: []string{"dynamodb", "@aws-sdk/client-dynamodb"}},
	{Name: "Cassandra", Category: catDatabase, Needles: []string{"cassandra", "cassandra-driver", "gocql"}},
	{Name: "Neo4j", Category: catDatabase, Needles: []string{"neo4j", "neo4j-driver"}},
	{Name: "ClickHouse", Category: catDatabase, Needles: []string{"clickhouse", "@clickhouse", "clickhouse-go"}},
	{Name: "Snowflake", Category: catDatabase, Needles: []string{"snowflake-sdk", "snowflake-connector-python", "snowflake"}},
	{Name: "BigQuery", Category: catDatabase, Needles: []string{"bigquery", "@google-cloud/bigquery"}},
	{Name: "Kafka", Category: catQueue, Needles: []string{"kafka", "kafkajs", "confluent-kafka", "sarama", "kafka-python"}},
	{Name: "RabbitMQ", Category: catQueue, Needles: []string{"amqp", "amqplib", "pika", "amqp091-go"}},
	{Name: "Celery", Category: catQueue, Needles: []string{"celery"}},
	{Name: "BullMQ / Bull", Category: catQueue, Needles: []string{"bull", "bullmq"}},
	{Name: "NATS", Category: catQueue, Needles: []string{"nats", "nats.go"}},
	{Name: "SQLAlchemy", Category: catORM, Needles: []string{"sqlalchemy"}},
	{Name: "Prisma", Category: catORM, Needles: []string{"prisma", "@prisma"}},
	{Name: "TypeORM", Category: catORM, Needles: []string{"typeorm"}},
	{Name: "Sequelize", Category: catORM, Needles: []string{"sequelize"}},
	{Name: "Drizzle", Category: catORM, Needles: []string{"drizzle-orm"}},
	{Name: "GORM", Category: catORM, Needles: []string{"gorm", "gorm.io"}},
	{Name: "Hibernate", Category: catORM, Needles: []string{"hibernate", "org.hibernate"}},
	{Name: "Entity Framework", Category: catORM, Needles: []string{"entityframeworkcore", "microsoft.entityframeworkcore"}},
	{Name: "React", Category: catFramework, Needles: []string{"react"}},
	{Name: "Next.js", Category: catFramework, Needles: []string{"next"}},
	{Name: "Vue", Category: catFramework, Needles: []string{"vue"}},
	{Name: "Angular", Category: catFramework, Needles: []string{"@angular"}},
	{Name: "Svelte", Category: catFramework, Needles: []string{"svelte", "@sveltejs"}},
	{Name: "React Native", Category: catFramework, Needles: []string{"react-native"}},
	{Name: "Electron", Category: catFramework, Needles: []string{"electron"}},
	{Name: "Express", Category: catFramework, Needles: []string{"express"}},
	{Name: "NestJS", Category: catFramework, Needles: []string{"@nestjs"}},
	{Name: "Fastify", Category: catFramework, Needles: []string{"fastify"}},
	{Name: "Django", Category: catFramework, Needles: []string{"django"}},
	{Name: "Flask", Category: catFramework, Needles: []string{"flask"}},
	{Name: "FastAPI", Category: catFramework, Needles: []string{"fastapi"}},
	{Name: "Spring", Category: catFramework, Needles: []string{"springframework", "spring-boot", "org.springframework"}},
	{Name: "Ruby on Rails", Category: catFramework, Needles: []string{"rails"}},
	{Name: "Laravel", Category: catFramework, Needles: []string{"laravel"}},
	{Name: "Gin", Category: catFramework, Needles: []string{"gin-gonic"}},
	{Name: "Echo", Category: catFramework, Needles: []string{"labstack/echo"}},
	{Name: "Fiber", Category: catFramework, Needles: []string{"gofiber"}},
	{Name: "ASP.NET Core", Category: catFramework, Needles: []string{"aspnetcore", "microsoft.aspnetcore"}},
	{Name: "Tailwind CSS", Category: catFramework, Needles: []string{"tailwindcss"}},
}

// Services recognised from hostnames in URLs.
var hostRules = []struct{ suffix, name, cat string }{
	{"api.stripe.com", "Stripe", catPayments}, {"amazonaws.com", "AWS", catCloud}, {"googleapis.com", "Google Cloud", catCloud},
	{"api.openai.com", "OpenAI", catAI}, {"api.anthropic.com", "Anthropic", catAI}, {"generativelanguage.googleapis.com", "Google Gemini", catAI},
	{"slack.com", "Slack", catComms}, {"api.twilio.com", "Twilio", catComms}, {"api.sendgrid.com", "SendGrid", catComms},
	{"api.mailgun.net", "Mailgun", catComms}, {"graph.facebook.com", "Meta Graph API", catSaaS}, {"api.github.com", "GitHub API", catSaaS},
	{"firebaseio.com", "Firebase", catCloud}, {"api.razorpay.com", "Razorpay", catPayments}, {"paypal.com", "PayPal", catPayments},
	{"sentry.io", "Sentry", catMonitoring}, {"supabase.co", "Supabase", catCloud}, {"azure.com", "Azure", catCloud},
	{"windows.net", "Azure", catCloud}, {"api.hubapi.com", "HubSpot", catSaaS}, {"myshopify.com", "Shopify", catSaaS},
	{"salesforce.com", "Salesforce", catSaaS}, {"api.mapbox.com", "Mapbox", catSaaS}, {"maps.googleapis.com", "Google Maps", catSaaS},
	{"api.twitter.com", "X (Twitter) API", catSaaS}, {"api.x.com", "X (Twitter) API", catSaaS}, {"api.telegram.org", "Telegram", catComms},
	{"discord.com", "Discord", catComms}, {"api.cloudinary.com", "Cloudinary", catCloud}, {"algolia.net", "Algolia", catSaaS},
}

var ignoredHosts = []string{
	"localhost", "127.0.0.1", "0.0.0.0", "example.com", "example.org", "example.net", "w3.org", "json-schema.org",
	"schemas.xmlsoap.org", "schemas.microsoft.com", "schemas.android.com", "purl.org", "apache.org", "gnu.org",
	"opensource.org", "creativecommons.org", "mozilla.org", "xmlns.com", "ietf.org", "semver.org", "spdx.org",
	"schema.org", "maven.apache.org", "registry.npmjs.org", "pypi.org", "your-domain.com", "yourdomain.com", "test.com",
}

func init() {
	for _, r := range rules {
		var parts []string
		for _, n := range r.Needles {
			parts = append(parts, regexp.QuoteMeta(n))
		}
		r.re = regexp.MustCompile(`(^|[^a-z0-9_])(` + strings.Join(parts, "|") + `)($|[^a-z0-9_])`)
	}
}

type Finding struct {
	Name     string   `json:"name"`
	Category string   `json:"category"`
	FoundVia []string `json:"found_via"`
	Files    int      `json:"files"`

	via   map[string]bool
	files map[string]bool
}

type HostStat struct {
	Host  string `json:"host"`
	Files int    `json:"files"`
	files map[string]bool
}

type Quality struct {
	TestFiles       int      `json:"test_files"`
	TestCodeLines   int      `json:"test_code_lines"`
	TestToCode      float64  `json:"test_to_code_ratio"`
	CI              []string `json:"ci"`
	Linters         []string `json:"linters_and_formatters"`
	Infrastructure  []string `json:"infrastructure"`
	HasReadme       bool     `json:"has_readme"`
	HasLicense      bool     `json:"has_license"`
	HasContributing bool     `json:"has_contributing"`
	HasSecurity     bool     `json:"has_security_policy"`
	HasChangelog    bool     `json:"has_changelog"`
}

type SecretStats struct {
	Total  int            `json:"possible_secrets"`
	Files  int            `json:"files_affected"`
	ByType map[string]int `json:"by_type"`
}

type Detector struct {
	findings map[string]*Finding
	hosts    map[string]*HostStat
	envVars  map[string]bool
	quality  Quality
	ci       map[string]bool
	linters  map[string]bool
	infra    map[string]bool
	secrets  SecretStats
	secFiles map[string]bool
}

func NewDetector() *Detector {
	return &Detector{
		findings: map[string]*Finding{}, hosts: map[string]*HostStat{}, envVars: map[string]bool{},
		ci: map[string]bool{}, linters: map[string]bool{}, infra: map[string]bool{},
		secrets: SecretStats{ByType: map[string]int{}}, secFiles: map[string]bool{},
	}
}

func (d *Detector) hit(name, cat, via, file string) {
	f := d.findings[name]
	if f == nil {
		f = &Finding{Name: name, Category: cat, via: map[string]bool{}, files: map[string]bool{}}
		d.findings[name] = f
	}
	f.via[via] = true
	if file != "" {
		f.files[file] = true
	}
}

func (d *Detector) matchRules(text, via, file string) {
	text = strings.ToLower(text)
	for _, r := range rules {
		if r.re.MatchString(text) {
			d.hit(r.Name, r.Category, via, file)
		}
	}
}

// AddDependencies matches rules against declared dependency names.
func (d *Detector) AddDependencies(deps []Dependency) {
	for _, dep := range deps {
		d.matchRules(dep.Name, "dependency", "")
	}
}

var (
	urlRe     = regexp.MustCompile(`https?://([A-Za-z0-9.-]+\.[A-Za-z]{2,})`)
	envVarRes = []*regexp.Regexp{
		regexp.MustCompile(`process\.env\.([A-Z][A-Z0-9_]{2,})`),
		regexp.MustCompile(`process\.env\[['"]([A-Z][A-Z0-9_]{2,})['"]\]`),
		regexp.MustCompile(`import\.meta\.env\.([A-Z][A-Z0-9_]{2,})`),
		regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\("([A-Z][A-Z0-9_]{2,})"\)`),
		regexp.MustCompile(`os\.environ(?:\.get)?[\[(]\s*['"]([A-Z][A-Z0-9_]{2,})['"]`),
		regexp.MustCompile(`os\.getenv\(\s*['"]([A-Z][A-Z0-9_]{2,})['"]`),
		regexp.MustCompile(`ENV(?:\.fetch\(|\[)['"]([A-Z][A-Z0-9_]{2,})['"]`),
		regexp.MustCompile(`System\.getenv\("([A-Z][A-Z0-9_]{2,})"\)`),
		regexp.MustCompile(`GetEnvironmentVariable\("([A-Z][A-Z0-9_]{2,})"\)`),
		regexp.MustCompile(`\benv\(\s*['"]([A-Z][A-Z0-9_]{2,})['"]`),
	}
	envFileLine = regexp.MustCompile(`^\s*(?:export\s+)?([A-Z][A-Z0-9_]{2,})\s*=`)
	secretRes   = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
		{"Private key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY`)},
		{"GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`)},
		{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
		{"Stripe live key", regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{20,}`)},
		{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
		{"OpenAI / Anthropic key", regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{32,}`)},
		{"Hard-coded password or token", regexp.MustCompile(`(?i)(?:password|passwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token)["']?\s*[:=]\s*["'][^"'\s$<{]{12,}["']`)},
	}
)

// ScanFile looks at one file's lines for imports, URLs, env vars and secrets.
func (d *Detector) ScanFile(fi *FileInfo, data []byte) {
	d.scanPath(fi)
	isCode := fi.Kind == kindCode
	isConfig := fi.Kind == kindConfig
	if !isCode && !isConfig {
		return
	}
	isEnvTemplate := strings.HasPrefix(strings.ToLower(path.Base(fi.Path)), ".env")
	inGoImport := false
	fileSecrets := 0
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if isCode {
			if fi.Language == "Go" {
				if strings.HasPrefix(t, "import (") {
					inGoImport = true
					continue
				}
				if inGoImport && t == ")" {
					inGoImport = false
				}
			}
			if inGoImport || isImportLine(t, fi.Language) {
				d.matchRules(t, "import", fi.Path)
			}
		}
		if isEnvTemplate {
			if m := envFileLine.FindStringSubmatch(t); m != nil {
				d.envVars[m[1]] = true
			}
			continue // template values are placeholders, not URLs or secrets
		}
		if !isCommentLine(t) {
			for _, m := range urlRe.FindAllStringSubmatch(t, -1) {
				d.addHost(strings.ToLower(m[1]), fi.Path)
			}
		}
		if isCode {
			for _, re := range envVarRes {
				for _, m := range re.FindAllStringSubmatch(t, -1) {
					d.envVars[m[1]] = true
				}
			}
		}
		for _, s := range secretRes {
			if n := len(s.re.FindAllStringIndex(t, -1)); n > 0 {
				d.secrets.ByType[s.name] += n
				d.secrets.Total += n
				fileSecrets += n
			}
		}
	}
	if fileSecrets > 0 {
		d.secFiles[fi.Path] = true
	}
}

func isImportLine(t, lang string) bool {
	switch {
	case strings.HasPrefix(t, "import ") || strings.HasPrefix(t, "from ") || strings.HasPrefix(t, "#include"):
		return true
	case strings.Contains(t, "require(") || strings.Contains(t, "require '") || strings.Contains(t, `require "`) || strings.Contains(t, "import("):
		return true
	case (lang == "Rust" || lang == "PHP") && strings.HasPrefix(t, "use "):
		return true
	case lang == "C#" && strings.HasPrefix(t, "using "):
		return true
	case lang == "Rust" && strings.HasPrefix(t, "extern crate"):
		return true
	}
	return false
}

func (d *Detector) addHost(host, file string) {
	host = strings.TrimSuffix(host, ".")
	for _, ig := range ignoredHosts {
		if host == ig || strings.HasSuffix(host, "."+ig) {
			return
		}
	}
	if strings.Contains(host, "example") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".test") {
		return
	}
	hs := d.hosts[host]
	if hs == nil {
		hs = &HostStat{Host: host, files: map[string]bool{}}
		d.hosts[host] = hs
	}
	hs.files[file] = true
	for _, hr := range hostRules {
		if host == hr.suffix || strings.HasSuffix(host, "."+hr.suffix) {
			d.hit(hr.name, hr.cat, "URL", file)
		}
	}
}

func (d *Detector) scanPath(fi *FileInfo) {
	p := strings.ToLower(fi.Path)
	base := path.Base(p)
	if fi.IsTest && fi.Kind == kindCode {
		d.quality.TestFiles++
		d.quality.TestCodeLines += fi.Code
	}
	switch {
	case strings.HasPrefix(p, ".github/workflows/"):
		d.ci["GitHub Actions"] = true
	case base == ".gitlab-ci.yml":
		d.ci["GitLab CI"] = true
	case strings.HasPrefix(p, ".circleci/"):
		d.ci["CircleCI"] = true
	case base == "jenkinsfile":
		d.ci["Jenkins"] = true
	case base == "azure-pipelines.yml":
		d.ci["Azure Pipelines"] = true
	case base == ".travis.yml":
		d.ci["Travis CI"] = true
	case base == "bitbucket-pipelines.yml":
		d.ci["Bitbucket Pipelines"] = true
	}
	linters := map[string]string{
		".eslintrc": "ESLint", "eslint.config": "ESLint", ".prettierrc": "Prettier", "prettier.config": "Prettier",
		".golangci": "golangci-lint", "ruff.toml": "Ruff", ".flake8": "Flake8", ".pylintrc": "Pylint", ".rubocop": "RuboCop",
		".editorconfig": "EditorConfig", "checkstyle": "Checkstyle", ".stylelintrc": "Stylelint", "biome.json": "Biome",
		"tsconfig.json": "TypeScript compiler config", ".pre-commit-config": "pre-commit", "mypy.ini": "mypy", "phpcs.xml": "PHP_CodeSniffer",
	}
	for k, v := range linters {
		if strings.HasPrefix(base, k) {
			d.linters[v] = true
		}
	}
	switch {
	case strings.HasPrefix(base, "dockerfile"):
		d.infra["Docker"] = true
	case strings.HasPrefix(base, "docker-compose") || strings.HasPrefix(base, "compose.y"):
		d.infra["Docker Compose"] = true
	case strings.HasSuffix(base, ".tf"):
		d.infra["Terraform"] = true
	case base == "chart.yaml":
		d.infra["Helm"] = true
	case base == "serverless.yml" || base == "serverless.yaml":
		d.infra["Serverless Framework"] = true
	case base == "vercel.json":
		d.infra["Vercel"] = true
	case base == "netlify.toml":
		d.infra["Netlify"] = true
	case base == "procfile":
		d.infra["Heroku-style Procfile"] = true
	case strings.HasPrefix(p, "k8s/") || strings.HasPrefix(p, "kubernetes/") || strings.Contains(p, "/k8s/"):
		d.infra["Kubernetes manifests"] = true
	}
	if !strings.Contains(p, "/") {
		switch {
		case strings.HasPrefix(base, "readme"):
			d.quality.HasReadme = true
		case strings.HasPrefix(base, "license") || strings.HasPrefix(base, "licence") || base == "copying":
			d.quality.HasLicense = true
		case strings.HasPrefix(base, "contributing"):
			d.quality.HasContributing = true
		case strings.HasPrefix(base, "security"):
			d.quality.HasSecurity = true
		case strings.HasPrefix(base, "changelog") || strings.HasPrefix(base, "changes") || strings.HasPrefix(base, "history"):
			d.quality.HasChangelog = true
		}
	}
	if strings.HasPrefix(p, ".github/security") {
		d.quality.HasSecurity = true
	}
}

// Results returns findings split into external services and building blocks.
func (d *Detector) Results() (services, stack []Finding) {
	for _, f := range d.findings {
		out := *f
		out.Files = len(f.files)
		for v := range f.via {
			out.FoundVia = append(out.FoundVia, v)
		}
		sort.Strings(out.FoundVia)
		if serviceCategories[f.Category] {
			services = append(services, out)
		} else {
			stack = append(stack, out)
		}
	}
	less := func(s []Finding) func(i, j int) bool {
		return func(i, j int) bool {
			if s[i].Category != s[j].Category {
				return s[i].Category < s[j].Category
			}
			return s[i].Name < s[j].Name
		}
	}
	sort.Slice(services, less(services))
	sort.Slice(stack, less(stack))
	return
}

func (d *Detector) Hosts() []HostStat {
	var out []HostStat
	for _, h := range d.hosts {
		out = append(out, HostStat{Host: h.Host, Files: len(h.files)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Files != out[j].Files {
			return out[i].Files > out[j].Files
		}
		return out[i].Host < out[j].Host
	})
	return out
}

func (d *Detector) EnvVars() []string { return sortedKeys(d.envVars) }

func (d *Detector) Quality(totalCode int) Quality {
	q := d.quality
	q.CI = sortedKeys(d.ci)
	q.Linters = sortedKeys(d.linters)
	q.Infrastructure = sortedKeys(d.infra)
	if nonTest := totalCode - q.TestCodeLines; nonTest > 0 {
		q.TestToCode = float64(q.TestCodeLines) / float64(nonTest)
	}
	return q
}

func (d *Detector) Secrets() SecretStats {
	s := d.secrets
	s.Files = len(d.secFiles)
	return s
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isCommentLine skips links in comments, which are usually docs, not calls.
func isCommentLine(t string) bool {
	for _, p := range []string{"//", "#", "*", "/*", "--", "<!--", ";"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}
