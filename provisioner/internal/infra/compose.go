package infra

import (
	"bytes"
	"text/template"
)

const ComposeTemplate = `services:
  app:
    image: {{.AppImage}}
    restart: unless-stopped
    networks: [private]
    env_file: [./.env]
    volumes:
      - ./storage:/var/www/html/storage
      - ./bootstrap-cache:/var/www/html/bootstrap-cache
    security_opt: [no-new-privileges:true]
    read_only: true
    mem_limit: 512m
    cpus: 1.0
    healthcheck:
      test: ["CMD-SHELL", "{{.AppHealthCheck}}"]
      interval: 30s
      timeout: 5s
      retries: 5
  web:
    image: {{.WebImage}}
    restart: unless-stopped
    networks:
      private: {}
      routing:
        aliases: [{{.WebAlias}}]
    expose: ["80"]
    security_opt: [no-new-privileges:true]
    mem_limit: 256m
    cpus: 0.5
    healthcheck:
      test: ["CMD-SHELL", "{{.WebHealthCheck}}"]
      interval: 30s
      timeout: 5s
      retries: 5
networks:
  private:
    name: {{.PrivateNetwork}}
    internal: true
  routing:
    name: {{.RoutingNetwork}}
    external: true
`

func RenderCompose(s DeploymentSpec) ([]byte, error) {
	t, err := template.New("compose").Parse(ComposeTemplate)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = t.Execute(&b, map[string]string{"AppImage": s.AppImage, "WebImage": s.WebImage, "PrivateNetwork": s.PrivateNetwork, "RoutingNetwork": s.RoutingNetwork, "WebAlias": s.WebAlias, "AppHealthCheck": s.AppHealthCheck, "WebHealthCheck": s.WebHealthCheck})
	return b.Bytes(), err
}
