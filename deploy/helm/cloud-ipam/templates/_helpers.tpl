{{- define "cloud-ipam.fullname" -}}
{{- default .Release.Name .Values.fullnameOverride | trunc 50 | trimSuffix "-" -}}
{{- end -}}

{{- define "cloud-ipam.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* selector labels; call with (dict "root" $ "component" "api") */}}
{{- define "cloud-ipam.selectorLabels" -}}
app.kubernetes.io/name: {{ include "cloud-ipam.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "cloud-ipam.labels" -}}
{{ include "cloud-ipam.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .root.Chart.Name .root.Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "cloud-ipam.image" -}}
{{- if .Values.image.digest -}}
{{ .Values.image.repository }}@{{ .Values.image.digest }}
{{- else -}}
{{ .Values.image.repository }}:{{ default .Chart.AppVersion .Values.image.tag }}
{{- end -}}
{{- end -}}

{{/* pod securityContext; call with (dict "root" $ "uid" 65532) */}}
{{- define "cloud-ipam.podSecurityContext" -}}
{{- $base := dict "runAsNonRoot" true "runAsUser" .uid "runAsGroup" .uid "fsGroup" .uid "seccompProfile" (dict "type" "RuntimeDefault") -}}
{{- toYaml (mergeOverwrite $base (deepCopy .root.Values.podSecurityContext)) -}}
{{- end -}}

{{- define "cloud-ipam.containerSecurityContext" -}}
{{- $base := dict "allowPrivilegeEscalation" false "readOnlyRootFilesystem" true "capabilities" (dict "drop" (list "ALL")) -}}
{{- toYaml (mergeOverwrite $base (deepCopy .Values.containerSecurityContext)) -}}
{{- end -}}

{{/* IPAM_MANAGED_SETTINGS as JSON: the typed settings (camelCase to the API's
snake_case), then managedSettings, which wins on a clash */}}
{{- define "cloud-ipam.managedSettings" -}}
{{- $out := dict -}}
{{- range $k, $val := .Values.settings }}{{ $_ := set $out (snakecase $k) $val }}{{ end -}}
{{- toJson (mergeOverwrite $out (deepCopy (default dict .Values.managedSettings))) -}}
{{- end -}}

{{/* IPAM_MANAGED_IAM as JSON, or "" when nothing is declared */}}
{{- define "cloud-ipam.managedIAM" -}}
{{- $i := .Values.iam -}}
{{- if or $i.identityProviders $i.groups $i.serviceAccounts -}}
{{- $sas := list -}}
{{- range $i.serviceAccounts }}
{{- $sa := dict "name" .name "roles" (default list .roles) -}}
{{- if .tokenSecret }}{{ $_ := set $sa "token_env" (include "cloud-ipam.saTokenEnv" .name) }}{{ end -}}
{{- $sas = append $sas $sa -}}
{{- end -}}
{{- toJson (dict "identity_providers" (default list $i.identityProviders) "groups" (default list $i.groups) "service_accounts" $sas) -}}
{{- end -}}
{{- end -}}

{{/* the variable holding a managed service account's token: sa-backup -> IPAM_SA_TOKEN_SA_BACKUP */}}
{{- define "cloud-ipam.saTokenEnv" -}}
IPAM_SA_TOKEN_{{ . | upper | replace "-" "_" }}
{{- end -}}

{{/* env shared by every ipamd container; call with (dict "root" $ "role" "web") */}}
{{- define "cloud-ipam.env" -}}
{{- $v := .root.Values -}}
- name: IPAM_DATABASE_URL
  valueFrom: {secretKeyRef: {name: {{ $v.database.existingSecret }}, key: DATABASE_URL}}
- {name: IPAM_DB_MAX_CONNS, value: {{ $v.database.maxConns | quote }}}
- {name: IPAM_PUBLIC_URL, value: {{ $v.publicURL | quote }}}
- {name: IPAM_TRUSTED_PROXIES, value: {{ join "," $v.trustedProxies | quote }}}
- {name: IPAM_RATE_LIMIT, value: {{ ternary "on" "off" $v.rateLimit.enabled | quote }}}
- {name: IPAM_RATE_LIMIT_PRINCIPAL, value: {{ $v.rateLimit.principal | quote }}}
- {name: IPAM_RATE_LIMIT_IP, value: {{ $v.rateLimit.ip | quote }}}
- {name: IPAM_LOG_LEVEL, value: {{ $v.logLevel | quote }}}
- {name: IPAM_AUTO_MIGRATE, value: "false"}
- {name: IPAM_ROLE, value: {{ .role | quote }}}
- {name: IPAM_MANAGED_SETTINGS, value: {{ include "cloud-ipam.managedSettings" .root | quote }}}
{{- if $v.metrics.tokenSecret }}
- name: IPAM_METRICS_TOKEN
  valueFrom: {secretKeyRef: {name: {{ $v.metrics.tokenSecret }}, key: IPAM_METRICS_TOKEN}}
{{- end }}
{{- if ne .role "worker" }}
{{- with $v.mfa.keySecret }}
- name: IPAM_MFA_KEY
  valueFrom: {secretKeyRef: {name: {{ . }}, key: IPAM_MFA_KEY}}
{{- end }}
- {name: IPAM_BOOTSTRAP_ADMIN_EMAIL, value: {{ $v.bootstrapAdmin.email | quote }}}
{{- with $v.bootstrapAdmin.existingSecret }}
- name: IPAM_BOOTSTRAP_ADMIN_PASSWORD
  valueFrom: {secretKeyRef: {name: {{ . }}, key: IPAM_BOOTSTRAP_ADMIN_PASSWORD}}
{{- end }}
{{- with include "cloud-ipam.managedIAM" .root }}
- {name: IPAM_MANAGED_IAM, value: {{ . | quote }}}
{{- end }}
{{- range $sa := $v.iam.serviceAccounts }}
{{- with $sa.tokenSecret }}
- name: {{ include "cloud-ipam.saTokenEnv" $sa.name }}
  valueFrom: {secretKeyRef: {name: {{ .secret }}, key: {{ .key }}}}
{{- end }}
{{- end }}
{{- end }}
{{- if or $v.proxy.http $v.proxy.https }}
- {name: HTTP_PROXY, value: {{ $v.proxy.http | quote }}}
- {name: HTTPS_PROXY, value: {{ $v.proxy.https | quote }}}
- {name: NO_PROXY, value: {{ join "," $v.proxy.noProxy | quote }}}
{{- end }}
{{- with $v.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/* pod spec fields shared by api and worker; call with (dict "root" $ "c" .Values.api "component" "api") */}}
{{- define "cloud-ipam.podScheduling" -}}
{{- $sel := dict "root" .root "component" .component -}}
{{- with .c.priorityClassName }}
priorityClassName: {{ . }}
{{- end }}
terminationGracePeriodSeconds: {{ .c.terminationGracePeriodSeconds }}
{{- if kindIs "slice" .c.topologySpread }}
topologySpreadConstraints:
{{- range .c.topologySpread }}
- {{ toYaml (merge (deepCopy .) (dict "labelSelector" (dict "matchLabels" (include "cloud-ipam.selectorLabels" $sel | fromYaml)))) | nindent 2 | trim }}
{{- end }}
{{- else if .c.topologySpread }}
topologySpreadConstraints:
{{- range list "topology.kubernetes.io/zone" "kubernetes.io/hostname" }}
  - maxSkew: 1
    topologyKey: {{ . }}
    whenUnsatisfiable: ScheduleAnyway
    labelSelector:
      matchLabels: {{- include "cloud-ipam.selectorLabels" $sel | nindent 8 }}
{{- end }}
{{- end }}
{{- with .root.Values.scheduling.nodeSelector }}
nodeSelector: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.scheduling.tolerations }}
tolerations: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.scheduling.affinity }}
affinity: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.extraVolumes }}
volumes: {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{/* the ipamd probes, on the named port http */}}
{{- define "cloud-ipam.probes" -}}
readinessProbe:
  httpGet: {path: /readyz, port: http}
  periodSeconds: 10
  timeoutSeconds: 3
livenessProbe:
  httpGet: {path: /healthz, port: http}
  periodSeconds: 10
  timeoutSeconds: 3
  failureThreshold: 6
{{- end -}}

{{/* object storage client for backup.target.type: image and env */}}
{{- define "cloud-ipam.storageImage" -}}
{{- $t := .Values.backup.target.type -}}
{{- index .Values.backup.images $t -}}
{{- end -}}

{{/* envFrom of the storage containers */}}
{{- define "cloud-ipam.storageEnvFrom" -}}
{{- with .Values.backup.target.credentialsSecret }}
envFrom: [{secretRef: {name: {{ . }}}}]
{{- end }}
{{- end -}}

{{- define "cloud-ipam.storageEnv" -}}
{{- $t := .Values.backup.target -}}
- {name: BUCKET, value: {{ $t.bucket | quote }}}
- {name: PREFIX, value: {{ $t.prefix | quote }}}
- {name: HOME, value: /tmp}
{{- if eq $t.type "s3" }}
{{- with $t.endpoint }}
- {name: AWS_ENDPOINT_URL, value: {{ . | quote }}}
{{- end }}
{{- with $t.region }}
- {name: AWS_DEFAULT_REGION, value: {{ . | quote }}}
{{- end }}
{{- else if eq $t.type "gcs" }}
- {name: CLOUDSDK_CONFIG, value: /tmp/gcloud}
{{- else }}
- {name: RCLONE_CONFIG_TARGET_TYPE, value: azureblob}
- {name: RCLONE_CONFIG_TARGET_ACCOUNT, value: {{ $t.azureAccount | quote }}}
- {name: RCLONE_CONFIG_TARGET_ENV_AUTH, value: "true"}
{{- end }}
{{- end -}}

{{/* shell command that uploads /backup/* to $BUCKET/$PREFIX<dir>; call with (dict "root" $ "dir" "db/") */}}
{{- define "cloud-ipam.upload" -}}
{{- $t := .root.Values.backup.target.type -}}
{{- if eq $t "s3" -}}
aws s3 cp /backup/ "s3://$BUCKET/${PREFIX}{{ .dir }}" --recursive
{{- else if eq $t "gcs" -}}
gcloud storage cp /backup/* "gs://$BUCKET/${PREFIX}{{ .dir }}"
{{- else -}}
rclone copy /backup "target:$BUCKET/${PREFIX}{{ .dir }}"
{{- end -}}
{{- end -}}

{{/* shell command that downloads the newest dump to /backup/ under its own name */}}
{{- define "cloud-ipam.fetchLatest" -}}
{{- $t := .Values.backup.target.type -}}
{{- if eq $t "s3" -}}
k=$(aws s3 ls "s3://$BUCKET/${PREFIX}db/" | awk '/-m[0-9]+\.dump$/ {print $4}' | sort | tail -n1) && [ -n "$k" ] && aws s3 cp "s3://$BUCKET/${PREFIX}db/$k" "/backup/$k"
{{- else if eq $t "gcs" -}}
o=$(gcloud storage ls "gs://$BUCKET/${PREFIX}db/*.dump" | sort | tail -n1) && [ -n "$o" ] && gcloud storage cp "$o" /backup/
{{- else -}}
f=$(rclone lsf "target:$BUCKET/${PREFIX}db/" --include '*-m*.dump' | sort | tail -n1) && [ -n "$f" ] && rclone copyto "target:$BUCKET/${PREFIX}db/$f" "/backup/$f"
{{- end -}}
{{- end -}}

{{/* the DNS egress rule every NetworkPolicy needs */}}
{{- define "cloud-ipam.dnsEgress" -}}
- ports: [{port: 53, protocol: UDP}, {port: 53, protocol: TCP}]
{{- end -}}

{{- define "cloud-ipam.databaseEgress" -}}
- ports: [{port: {{ .Values.networkPolicy.database.port }}, protocol: TCP}]
  {{- with .Values.networkPolicy.database.to }}
  to: {{ toYaml . | nindent 4 }}
  {{- end }}
{{- end -}}

{{/* render-time checks; included once, from the api Deployment */}}
{{- define "cloud-ipam.checks" -}}
{{- $v := .Values -}}
{{- if $v.strict }}
{{- $missing := list -}}
{{- if or (not (hasPrefix "https://" $v.publicURL)) (eq $v.publicURL "https://ipam.example.com") }}{{ $missing = append $missing "publicURL (an https URL other than the example)" }}{{ end -}}
{{- if not $v.trustedProxies }}{{ $missing = append $missing "trustedProxies" }}{{ end -}}
{{- if not $v.mfa.keySecret }}{{ $missing = append $missing "mfa.keySecret" }}{{ end -}}
{{- if not $v.metrics.tokenSecret }}{{ $missing = append $missing "metrics.tokenSecret" }}{{ end -}}
{{- if not $v.bootstrapAdmin.existingSecret }}{{ $missing = append $missing "bootstrapAdmin.existingSecret" }}{{ end -}}
{{- with $missing }}
{{- fail (printf "strict: set %s" (join ", " .)) }}
{{- end }}
{{- end }}
{{- /* a managed URL on a port the worker's NetworkPolicy blocks fails quietly at runtime: fail here */ -}}
{{- if $v.networkPolicy.enabled }}
{{- $ms := include "cloud-ipam.managedSettings" . | fromJson -}}
{{- range $key := list "alertmanager_url" "elastic_url" "splunk_hec_url" }}
{{- with get $ms $key }}
{{- $u := urlParse . -}}
{{- $port := ternary 443 80 (eq $u.scheme "https") -}}
{{- if and (contains ":" $u.host) (not (hasSuffix "]" $u.host)) }}{{ $port = splitList ":" $u.host | last | atoi }}{{ end -}}
{{- $ok := false -}}
{{- range $v.networkPolicy.workerEgress }}
{{- if not .ports }}{{ $ok = true }}{{ end -}}
{{- range .ports }}
{{- $lo := int (.port | default 0) -}}
{{- if or (eq $lo $port) (and .endPort (le $lo $port) (le $port (int .endPort))) }}{{ $ok = true }}{{ end -}}
{{- end }}
{{- end }}
{{- if not $ok }}
{{- fail (printf "networkPolicy.workerEgress blocks port %d of %s (%s): add {port: %d, protocol: TCP}" $port $key . $port) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end -}}
