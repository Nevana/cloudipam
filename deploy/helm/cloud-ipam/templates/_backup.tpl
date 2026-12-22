{{/* the pod of the backup CronJob and of the pre-upgrade backup Job */}}
{{- define "cloud-ipam.backupPod" -}}
serviceAccountName: {{ include "cloud-ipam.fullname" . }}-backup
restartPolicy: Never
securityContext: {{- include "cloud-ipam.podSecurityContext" (dict "root" $ "uid" 999) | nindent 2 }}
volumes:
  - {name: backup, emptyDir: {sizeLimit: {{ .Values.backup.scratchSizeLimit }}}}
  - {name: tmp, emptyDir: {}}
initContainers:
  - name: dump
    image: {{ .Values.backup.images.postgres }} # client major version must match the server
    command: [sh, -c]
    # The name carries the newest migration (m<N>): restore only under an ipamd that has it.
    args: ['m=$(psql "$DATABASE_URL" -Atc "SELECT max(version) FROM schema_migrations") && pg_dump -Fc --no-owner -d "$DATABASE_URL" -f "/backup/ipam-$(date -u +%Y%m%dT%H%M%SZ)-m$m.dump"']
    env:
      - name: DATABASE_URL
        valueFrom: {secretKeyRef: {name: {{ .Values.backup.databaseSecret }}, key: DATABASE_URL}}
    volumeMounts: [{name: backup, mountPath: /backup}]
    resources: {{- toYaml .Values.backup.resources | nindent 6 }}
    securityContext: {{- include "cloud-ipam.containerSecurityContext" . | nindent 6 }}
containers:
  - name: upload
    image: {{ include "cloud-ipam.storageImage" . }}
    command: [sh, -c]
    args: [{{ include "cloud-ipam.upload" (dict "root" $ "dir" "db/") | quote }}]
    env: {{- include "cloud-ipam.storageEnv" . | nindent 6 }}
    {{- include "cloud-ipam.storageEnvFrom" . | nindent 4 }}
    volumeMounts: [{name: backup, mountPath: /backup}, {name: tmp, mountPath: /tmp}]
    resources: {{- toYaml .Values.backup.resources | nindent 6 }}
    securityContext: {{- include "cloud-ipam.containerSecurityContext" . | nindent 6 }}
{{- end -}}
