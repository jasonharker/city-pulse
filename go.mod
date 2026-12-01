module github.com/jasonharker/city-pulse

go 1.27.2

// npm installs the lint tools here (package.json), and some ship Go files.
ignore ./node_modules

require (
	github.com/jackc/pgx/v5 v5.11.0
	golang.org/x/text v0.44.0
)

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	golang.org/x/sync v0.25.0 // indirect
)
