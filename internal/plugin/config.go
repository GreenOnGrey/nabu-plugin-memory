package plugin

// Config is the environment of the memory plugin.
type Config struct {
	DatabaseURL  string
	Addr         string
	Version      string
	CoreURL      string
	PublicAPIURL string
	JWKSURL      string
	WebDir       string
	Secret       string
}
