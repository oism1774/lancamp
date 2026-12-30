#!/bin/bash
# Один раз, в AWS CloudShell: разрешает GitHub Actions этого репозитория класть
# сборки в S3. Ключей нет: GitHub предъявляет подписанный токен, AWS проверяет,
# что он из ветки main именно этого репозитория, и даёт доступ на час.
# Повторный запуск ничего не портит.
#
# В CloudShell нужен один файл, поэтому сначала собери его: deploy/pack-setup > aws-setup.sh
set -euo pipefail

BUCKET=lancamp-files-khandev
REGION=eu-north-1
ROLE=lancamp-github-release
# С июля 2026 GitHub пишет в токен ещё и номера владельца и репозитория.
# Имена два: до переезда репозиторий назывался lancamp-app. Номер у него тот же.
SUBS='"repo:oism1774@255731294/lancamp@1513074761:ref:refs/heads/main","repo:oism1774@255731294/lancamp-app@1513074761:ref:refs/heads/main"'
HOST=token.actions.githubusercontent.com
export AWS_PAGER="" AWS_DEFAULT_REGION=$REGION

ACCOUNT=$(aws sts get-caller-identity --query Account --output text)
aws s3api head-bucket --bucket "$BUCKET" >/dev/null || { echo "В этом аккаунте AWS нет бакета $BUCKET. Проверь, под кем ты вошёл."; exit 1; }
T=$(mktemp -d)

echo "1/4 Знакомлю AWS с GitHub"
PROVIDER=arn:aws:iam::$ACCOUNT:oidc-provider/$HOST
if known=$(aws iam get-open-id-connect-provider --open-id-connect-provider-arn "$PROVIDER" --query ClientIDList --output text 2>/dev/null); then
  [[ $known == *sts.amazonaws.com* ]] || aws iam add-client-id-to-open-id-connect-provider --open-id-connect-provider-arn "$PROVIDER" --client-id sts.amazonaws.com
else
  aws iam create-open-id-connect-provider --url "https://$HOST" --client-id-list sts.amazonaws.com >/dev/null
fi

echo "2/4 Роль $ROLE: может только класть сборки"
cat > "$T/trust.json" <<J
{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"sts:AssumeRoleWithWebIdentity",
 "Principal":{"Federated":"$PROVIDER"},
 "Condition":{"StringEquals":{"$HOST:aud":"sts.amazonaws.com","$HOST:sub":[$SUBS]}}}]}
J
cat > "$T/allow.json" <<J
{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:PutObject","Resource":[
 "arn:aws:s3:::$BUCKET/LANCamp-Setup.exe","arn:aws:s3:::$BUCKET/lancamp.deb",
 "arn:aws:s3:::$BUCKET/deploy/lancamp-link.tar.gz","arn:aws:s3:::$BUCKET/deploy/lancamp-link.tar.gz.sha256",
 "arn:aws:s3:::$BUCKET/deploy/lancamp-update"]}]}
J
if aws iam get-role --role-name "$ROLE" >/dev/null 2>&1; then
  aws iam update-assume-role-policy --role-name "$ROLE" --policy-document "file://$T/trust.json"
else
  aws iam create-role --role-name "$ROLE" --assume-role-policy-document "file://$T/trust.json" >/dev/null
fi
aws iam put-role-policy --role-name "$ROLE" --policy-name release --policy-document "file://$T/allow.json"

echo "3/4 Файлы для сервера и GitHub"
cat > "$T/lancamp-update" <<'UPDATER'
@@UPDATER@@
UPDATER
aws s3api put-object --bucket "$BUCKET" --key deploy/lancamp-update --body "$T/lancamp-update" --content-type text/plain >/dev/null
echo "arn:aws:iam::$ACCOUNT:role/$ROLE" > "$T/role.txt" # это имя, не секрет
aws s3api put-object --bucket "$BUCKET" --key deploy/role.txt --body "$T/role.txt" --content-type text/plain >/dev/null

echo "4/4 Проверяю, что папка deploy читается снаружи"
PUBLIC=https://$BUCKET.s3.$REGION.amazonaws.com/deploy/role.txt
if ! curl -fsS -o /dev/null "$PUBLIC" 2>/dev/null; then
  aws s3api get-bucket-policy --bucket "$BUCKET" --query Policy --output text > "$T/policy.json" 2>/dev/null || echo '{"Version":"2012-10-17","Statement":[]}' > "$T/policy.json"
  python3 - "$T/policy.json" "$BUCKET" <<'P'
import json, sys
path, bucket = sys.argv[1:]
policy = json.load(open(path))
rules = policy["Statement"] if isinstance(policy["Statement"], list) else [policy["Statement"]]
policy["Statement"] = [r for r in rules if r.get("Sid") != "LANCampDeploy"] + [{
    "Sid": "LANCampDeploy", "Effect": "Allow", "Principal": "*",
    "Action": "s3:GetObject", "Resource": f"arn:aws:s3:::{bucket}/deploy/*"}]
json.dump(policy, open(path, "w"))
P
  aws s3api put-bucket-policy --bucket "$BUCKET" --policy "file://$T/policy.json"
  sleep 5
  curl -fsS -o /dev/null "$PUBLIC" || { echo "Папка deploy не читается снаружи. Пришли этот вывод Claude."; exit 1; }
fi
rm -rf "$T"
echo "ГОТОВО. Роль: $ROLE"
