package provision

const ComposeTemplate = `services:
  app:
    image: {{.AppImage}}
    restart: unless-stopped
    networks: [school]
    volumes:
      - ./storage:/var/www/html/storage
      - ./bootstrap-cache:/var/www/html/bootstrap-cache
    security_opt: [no-new-privileges:true]
    read_only: true
    mem_limit: 512m
    cpus: 1.0
    healthcheck:
      test: ["CMD-SHELL", "php -v >/dev/null"]
      interval: 30s
      timeout: 5s
      retries: 5
  web:
    image: {{.WebImage}}
    restart: unless-stopped
    networks: [school]
    expose: ["80"]
    security_opt: [no-new-privileges:true]
    mem_limit: 256m
    cpus: 0.5
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1/health >/dev/null"]
      interval: 30s
      timeout: 5s
      retries: 5
networks:
  school:
    name: {{.ProjectName}}_network
    internal: true
`
