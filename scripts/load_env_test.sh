#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
. "$ROOT/scripts/load-env.sh"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cat > "$TMP/env" <<'EOF'
AIGW_SES_SECRET_ID=file-id
AIGW_SES_SECRET_KEY=file-key
AIGW_SES_FROM_EMAIL=noreply@example.com
AIGW_SES_TEMPLATE_ID=12345
AIGW_EMAIL_CODE_MAX_PER_HOUR=8
NOT_A_DEPLOY_KEY=ignored
EOF

unset AIGW_SES_SECRET_ID AIGW_SES_SECRET_KEY AIGW_SES_FROM_EMAIL AIGW_SES_TEMPLATE_ID AIGW_EMAIL_CODE_MAX_PER_HOUR NOT_A_DEPLOY_KEY
load_env_file "$TMP/env"
[ "$AIGW_SES_SECRET_ID" = "file-id" ]
[ "$AIGW_SES_SECRET_KEY" = "file-key" ]
[ "$AIGW_SES_FROM_EMAIL" = "noreply@example.com" ]
[ "$AIGW_SES_TEMPLATE_ID" = "12345" ]
[ "$AIGW_EMAIL_CODE_MAX_PER_HOUR" = "8" ]
[ -z "${NOT_A_DEPLOY_KEY:-}" ]

AIGW_SES_SECRET_ID=already-set
load_env_file "$TMP/env"
[ "$AIGW_SES_SECRET_ID" = "already-set" ]
echo "load-env ok"
