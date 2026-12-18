terraform {
  required_providers {
    docker = {
      source  = "kreuzwerker/docker"
      version = "~> 3.6"
    }
  }
}
provider "docker" {}

variable "app_image" {
  type        = string
  description = "Immutable application image reference, preferably a digest."
}
variable "gotenberg_image" {
  type    = string
  default = "gotenberg/gotenberg:8.40.0"
}

resource "docker_network" "render" {
  name     = "renderpdf-render"
  internal = true
}
resource "docker_network" "egress" {
  name = "renderpdf-egress"
}
resource "docker_image" "app" {
  name         = var.app_image
  keep_locally = true
}
resource "docker_image" "gotenberg" {
  name         = var.gotenberg_image
  keep_locally = true
}
resource "docker_container" "gotenberg" {
  name     = "renderpdf-gotenberg"
  image    = docker_image.gotenberg.image_id
  restart  = "unless-stopped"
  env      = ["CHROMIUM_DISABLE_JAVASCRIPT=true", "CHROMIUM_DENY_PRIVATE_IPS=true", "CHROMIUM_DENY_PUBLIC_IPS=true", "API_DISABLE_DOWNLOAD_FROM=true"]
  memory   = 1536
  shm_size = 256
  networks_advanced {
    name    = docker_network.render.name
    aliases = ["gotenberg"]
  }
}
resource "docker_container" "app" {
  for_each      = toset(["api", "worker"])
  name          = "renderpdf-${each.key}"
  image         = docker_image.app.image_id
  command       = ["/app/${each.key}"]
  restart       = "unless-stopped"
  read_only     = true
  init          = true
  memory        = 1536
  security_opts = ["no-new-privileges:true"]
  capabilities { drop = ["ALL"] }
  tmpfs = { "/tmp" = "size=256m,mode=1777,noexec,nosuid" }
  mounts {
    type      = "bind"
    source    = "/run/secrets/renderpdf.env"
    target    = "/run/secrets/renderpdf.env"
    read_only = true
  }
  networks_advanced { name = docker_network.render.name }
  networks_advanced { name = docker_network.egress.name }
  dynamic "ports" {
    for_each = each.key == "api" ? [1] : []
    content {
      internal = 8080
      external = 8080
      ip       = "127.0.0.1"
    }
  }
  healthcheck {
    test     = ["CMD", "/app/${each.key}", "health"]
    interval = "10s"
    timeout  = "4s"
    retries  = 5
  }
  depends_on = [docker_container.gotenberg]
}
