package config

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DB, Redis, Gotenberg                     string
	Endpoint, PublicEndpoint, Bucket, Region string
	AccessKey, SecretKey                     string
	Password, Secret, WebhookSecret          string
	Monthly, Rate, Concurrency               int
	InitBucket                               bool
}

func Load() (Config, error) {
	f, err := os.Open("/run/secrets/renderpdf.env")
	if err == nil {
		defer f.Close()
		s := bufio.NewScanner(f)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || k == "" {
				return Config{}, errors.New("invalid configuration file")
			}
			if _, existing := os.LookupEnv(k); !existing {
				if err := os.Setenv(k, v); err != nil {
					return Config{}, err
				}
			}
		}
		if err := s.Err(); err != nil {
			return Config{}, err
		}
	} else if !os.IsNotExist(err) {
		return Config{}, err
	}
	env := os.Getenv
	c := Config{
		DB: env("DATABASE_URL"), Redis: env("REDIS_URL"), Gotenberg: env("GOTENBERG_URL"),
		Endpoint: env("S3_ENDPOINT"), PublicEndpoint: env("S3_PUBLIC_ENDPOINT"),
		Bucket: env("S3_BUCKET"), Region: env("S3_REGION"),
		AccessKey: env("S3_ACCESS_KEY"), SecretKey: env("S3_SECRET_KEY"),
		Password: env("ADMIN_PASSWORD"), Secret: env("APP_SECRET"), WebhookSecret: env("WEBHOOK_SECRET"),
		InitBucket: env("INIT_BUCKET") == "true", Monthly: 10000, Rate: 600, Concurrency: 6,
	}
	if c.PublicEndpoint == "" {
		c.PublicEndpoint = c.Endpoint
	}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	for k, p := range map[string]*int{"MONTHLY_LIMIT": &c.Monthly, "RATE_LIMIT": &c.Rate, "CONCURRENCY": &c.Concurrency} {
		if env(k) != "" {
			n, err := strconv.Atoi(env(k))
			if err != nil || n < 1 || n > 2147483647 {
				return c, errors.New("invalid " + k)
			}
			*p = n
		}
	}
	if len(c.Password) < 12 || len(c.Secret) < 32 || len(c.WebhookSecret) < 32 || c.WebhookSecret == c.Secret || c.DB == "" || c.Redis == "" || c.AccessKey == "" || c.SecretKey == "" || c.Bucket == "" || c.Gotenberg == "" || c.Concurrency > 128 {
		return c, errors.New("missing or unsafe service configuration")
	}
	return c, nil
}
