# Committed on purpose: nothing here is a secret.

state_bucket = "lab-boot-state-1234"

# The version of each secret an environment runs. Empty means "not yet": the
# container exists, nothing is mounted.
secret_versions = {
  tst = {
    APP_COOKIE_KEY = "2"
  }
  stg = {}
  prd = {}
}

# Defaults that are decisions, restated so they are visible here:
#   placeholder_image = ghcr.io/impulseframework/welcome@sha256:2d292c5d0ef6a47b8bbe2457288f5a0aed7588d8abf394ef08a07f5df55634cf
