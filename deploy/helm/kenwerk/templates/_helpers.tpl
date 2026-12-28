{{/* SPDX-License-Identifier: Apache-2.0 */}}
{{- define "kenwerk.labels" -}}
app.kubernetes.io/name: kenwerk
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}

{{- define "kenwerk.claim" -}}
{{- .Values.persistence.existingClaim | default (printf "%s-data" .Release.Name) }}
{{- end }}

{{/* The worker's values. Each has its default here, not only in values.yaml, because */}}
{{/* helm upgrade --reuse-values keeps the values of the release before, which had none (spec 120, D5). */}}
{{- define "kenwerk.backupClaim" -}}
{{- dig "persistence" "existingClaim" "" (.Values.backup | default dict) | default (printf "%s-backups" .Release.Name) }}
{{- end }}

{{/* The backup image, which runs the worker and the step that makes the application role. */}}
{{- define "kenwerk.backupImage" -}}
{{- $own := dig "image" dict (.Values.backup | default dict) -}}
{{- $init := .Values.databaseInit.image -}}
"{{ $own.repository | default $init.repository }}:{{ $own.tag | default $init.tag | default .Chart.AppVersion }}"
{{- end }}

{{/* The scanner the pods ask (spec 111): the one set, or the clamd of this chart when it is on. */}}
{{- define "kenwerk.virusScannerUrl" -}}
{{- if .Values.virusScanner.url -}}
{{- .Values.virusScanner.url -}}
{{- else if .Values.virusScanner.clamd.enabled -}}
{{- printf "clamd://%s-clamd:3310" .Release.Name -}}
{{- end -}}
{{- end }}

{{/*
One optional service on the rules of spec 115, D1 and D2: a Deployment, a Service and a
NetworkPolicy. Only the app's pods reach it, on its port, and it reaches nobody, DNS included.
It runs read-only, without capabilities, not as root, with memory-backed scratch folders of a
fixed size, with limits, and without a service-account token or service links. Call with a
dict of root, name (the component), section (its values: image, port, user, resources and
scratch) and env (a list of the container's variables). The label
kenwerk.io/optional-service is what scripts/deploy-check/optional-services-helm.py checks.
*/}}
{{- define "kenwerk.optionalService" -}}
{{- $root := .root -}}
{{- $section := .section -}}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ $root.Release.Name }}-{{ .name }}
  labels:
    {{- include "kenwerk.labels" $root | nindent 4 }}
    kenwerk.io/optional-service: {{ .name | quote }}
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: {{ $root.Release.Name }}
      app.kubernetes.io/component: {{ .name }}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: kenwerk
        app.kubernetes.io/instance: {{ $root.Release.Name }}
        app.kubernetes.io/component: {{ .name }}
        kenwerk.io/optional-service: {{ .name | quote }}
    spec:
      automountServiceAccountToken: false
      enableServiceLinks: false
      securityContext:
        runAsNonRoot: true
        runAsUser: {{ $section.user }}
        runAsGroup: {{ $section.user }}
        fsGroup: {{ $section.user }}
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: {{ .name }}
          image: "{{ $section.image.repository }}:{{ $section.image.tag | default $root.Chart.AppVersion }}"
          imagePullPolicy: {{ $root.Values.image.pullPolicy }}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
          ports:
            - name: service
              containerPort: {{ $section.port }}
          env:
            {{- toYaml .env | nindent 12 }}
          # A TCP check, because the service's own answers may ask for its password.
          readinessProbe:
            tcpSocket:
              port: service
          livenessProbe:
            tcpSocket:
              port: service
            initialDelaySeconds: 10
          resources:
            limits:
              {{- required (printf "the limits of %s are required" .name) $section.resources.limits | toYaml | nindent 14 }}
            {{- with $section.resources.requests }}
            requests:
              {{- toYaml . | nindent 14 }}
            {{- end }}
          volumeMounts:
            {{- range $i, $scratch := $section.scratch }}
            - name: scratch-{{ $i }}
              mountPath: {{ $scratch.path }}
            {{- end }}
      volumes:
        {{- range $i, $scratch := $section.scratch }}
        - name: scratch-{{ $i }}
          emptyDir:
            medium: Memory
            sizeLimit: {{ required "every scratch folder needs a size" $scratch.size }}
        {{- end }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ $root.Release.Name }}-{{ .name }}
  labels:
    {{- include "kenwerk.labels" $root | nindent 4 }}
spec:
  selector:
    app.kubernetes.io/instance: {{ $root.Release.Name }}
    app.kubernetes.io/component: {{ .name }}
  ports:
    - name: service
      port: {{ $section.port }}
      targetPort: service
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{ $root.Release.Name }}-{{ .name }}
  labels:
    {{- include "kenwerk.labels" $root | nindent 4 }}
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/instance: {{ $root.Release.Name }}
      app.kubernetes.io/component: {{ .name }}
  # Egress is listed with no rule, so the service reaches nobody, DNS included.
  policyTypes: [Ingress, Egress]
  ingress:
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: kenwerk
              app.kubernetes.io/instance: {{ $root.Release.Name }}
            matchExpressions:
              - key: app.kubernetes.io/component
                operator: In
                values: [api, worker]
      ports:
        - protocol: TCP
          port: {{ $section.port }}
{{- end }}

{{/* The app's variables of one helper: its address and its password from the release's secret. */}}
{{- define "kenwerk.helperEnv" -}}
- name: {{ .prefix }}_URL
  value: "http://{{ .root.Release.Name }}-{{ .name }}:{{ .section.port }}"
- name: {{ .prefix }}_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .root.Values.existingSecret }}
      key: {{ .section.passwordKey }}
{{- end }}


{{/* What every container of Kenwerk may do: nothing beyond its own files. */}}
{{- define "kenwerk.containerSecurity" -}}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: [ALL]
{{- end }}

{{/* The secrets the server reads: the application role and master.key, never the owner of */}}
{{/* the tables or the backup key (spec 120, D4). The certificate of a managed database is optional. */}}
{{- define "kenwerk.serverSecrets" -}}
- name: secrets
  projected:
    sources:
      - secret:
          name: {{ .Values.existingSecret }}
          items:
            - { key: database-url, path: database-url }
            - { key: master-key, path: master-key }
      - secret:
          name: {{ .Values.existingSecret }}
          optional: true
          items:
            - { key: database-ca.pem, path: database-ca.pem }
{{- end }}

{{/* The secrets of the worker: also the owner of the tables, and the backup key on its own, */}}
{{/* optional, so a Secret of the release before still starts a worker that migrates (spec 120, D5). */}}
{{- define "kenwerk.workerSecrets" -}}
- name: worker-secrets
  projected:
    sources:
      - secret:
          name: {{ .Values.existingSecret }}
          items:
            - { key: database-url, path: database-url }
            - { key: migrate-database-url, path: migrate-database-url }
            - { key: master-key, path: master-key }
      - secret:
          name: {{ .Values.existingSecret }}
          optional: true
          items:
            - { key: database-ca.pem, path: database-ca.pem }
- name: backup-key
  secret:
    secretName: {{ .Values.existingSecret }}
    optional: true
    items:
      - { key: backup-key, path: backup-key }
{{- end }}

{{/* The step that makes the application role, as the owner, from the backup image (spec 099). */}}
{{- define "kenwerk.databaseRole" -}}
- name: database-role
  image: {{ include "kenwerk.backupImage" . }}
  imagePullPolicy: {{ .Values.image.pullPolicy }}
  args: [app-role]
  {{- include "kenwerk.containerSecurity" . | nindent 2 }}
  env:
    - name: KENWERK_DATABASE_URL_FILE
      value: /run/secrets/kenwerk/database-url
    - name: KENWERK_MIGRATE_DATABASE_URL_FILE
      value: /run/secrets/kenwerk/migrate-database-url
    - name: HOME
      value: /tmp
  resources:
    {{- toYaml .Values.resources | nindent 4 }}
  volumeMounts:
    - name: worker-tmp
      mountPath: /tmp
    - name: worker-secrets
      mountPath: /run/secrets/kenwerk
      readOnly: true
{{- end }}

{{/* The server of one role. Call with a dict of root and role. */}}
{{- define "kenwerk.serverContainer" -}}
{{- $root := .root -}}
- name: kenwerk
  image: "{{ $root.Values.image.repository }}:{{ $root.Values.image.tag | default $root.Chart.AppVersion }}"
  imagePullPolicy: {{ $root.Values.image.pullPolicy }}
  {{- include "kenwerk.containerSecurity" . | nindent 2 }}
  ports:
    - name: http
      containerPort: 8080
  env:
    - name: KENWERK_ROLE
      value: {{ .role }}
    - name: KENWERK_PUBLIC_URL
      value: {{ required "publicUrl is required" $root.Values.publicUrl | quote }}
    - name: KENWERK_DATA_DIR
      value: /var/lib/kenwerk
    - name: KENWERK_MASTER_KEY_FILE
      value: /run/secrets/kenwerk/master-key
    - name: KENWERK_DATABASE_URL_FILE
      value: /run/secrets/kenwerk/database-url
    # The worker migrates; the server waits on its page until it has (spec 070, spec 120).
    - name: KENWERK_MIGRATE_ON_START
      value: "false"
    - name: KENWERK_METRICS_TOKEN
      valueFrom:
        secretKeyRef:
          name: {{ $root.Values.existingSecret }}
          key: metrics-token
          optional: true
    # When set, the client secret of the Nextcloud connection comes from here and the screen only
    # shows that it is set (spec 127, D50).
    - name: KENWERK_NEXTCLOUD_CLIENT_SECRET
      valueFrom:
        secretKeyRef:
          name: {{ $root.Values.existingSecret }}
          key: nextcloud-client-secret
          optional: true
    # The same for the key of the AI model (spec 127, D86).
    - name: KENWERK_AI_KEY
      valueFrom:
        secretKeyRef:
          name: {{ $root.Values.existingSecret }}
          key: ai-key
          optional: true
    # The server that key belongs to, and the only one it is sent to. Kenwerk does not start with a
    # key and no address.
    - name: KENWERK_AI_ADDRESS
      valueFrom:
        secretKeyRef:
          name: {{ $root.Values.existingSecret }}
          key: ai-address
          optional: true
    {{- if $root.Values.pdfHelper.enabled }}
    {{- include "kenwerk.helperEnv" (dict "root" $root "name" "pdf" "prefix" "KENWERK_PDF" "section" $root.Values.pdfHelper) | nindent 4 }}
    {{- end }}
    {{- if $root.Values.officeHelper.enabled }}
    {{- include "kenwerk.helperEnv" (dict "root" $root "name" "office" "prefix" "KENWERK_OFFICE" "section" $root.Values.officeHelper) | nindent 4 }}
    {{- end }}
    {{- if eq $root.Values.mode "split" }}
    - name: KENWERK_NATS_URL
      value: {{ required "natsUrl is required with mode split" $root.Values.natsUrl | quote }}
    {{- end }}
    {{- with $root.Values.trustedProxies }}
    - name: KENWERK_TRUSTED_PROXIES
      value: {{ . | quote }}
    {{- end }}
    {{- with include "kenwerk.virusScannerUrl" $root }}
    - name: KENWERK_VIRUS_SCANNER_URL
      value: {{ . | quote }}
    {{- end }}
    {{- with $root.Values.virusScanner.timeout }}
    - name: KENWERK_VIRUS_SCANNER_TIMEOUT
      value: {{ . | quote }}
    {{- end }}
    - name: KENWERK_VIRUS_SCANNER_MAX_FILE_MIB
      value: {{ $root.Values.virusScanner.maxFileMiB | int | quote }}
    - name: KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB
      value: {{ $root.Values.virusScanner.maxScanMiB | int | quote }}
    {{- with $root.Values.extraEnv }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
  livenessProbe:
    httpGet:
      path: /livez
      port: http
  readinessProbe:
    httpGet:
      path: /readyz
      port: http
  resources:
    {{- toYaml $root.Values.resources | nindent 4 }}
  volumeMounts:
    - name: data
      mountPath: /var/lib/kenwerk
    - name: tmp
      mountPath: /tmp
    - name: secrets
      mountPath: /run/secrets/kenwerk
      readOnly: true
{{- end }}

{{/* The worker (spec 120): kenwerk worker run in the backup image. It alone holds the owner of */}}
{{/* the tables, the backup key and the backups, and has a scratch folder of its own. */}}
{{- define "kenwerk.workerContainer" -}}
{{- $backup := .Values.backup | default dict -}}
- name: backup
  image: {{ include "kenwerk.backupImage" . }}
  imagePullPolicy: {{ .Values.image.pullPolicy }}
  {{- include "kenwerk.containerSecurity" . | nindent 2 }}
  env:
    - name: KENWERK_WORKER_PLATFORM
      value: kubernetes
    - name: KENWERK_DATA_DIR
      value: /var/lib/kenwerk
    - name: KENWERK_MASTER_KEY_FILE
      value: /run/secrets/kenwerk/master-key
    - name: KENWERK_DATABASE_URL_FILE
      value: /run/secrets/kenwerk/database-url
    - name: KENWERK_MIGRATE_DATABASE_URL_FILE
      value: /run/secrets/kenwerk/migrate-database-url
    - name: KENWERK_BACKUP_DIR
      value: /backups
    - name: KENWERK_BACKUP_KEY_FILE
      value: /run/secrets/kenwerk-backup/backup-key
    # Packed, encrypted, with every backup: the addresses and master.key, never the backup key.
    - name: KENWERK_BACKUP_SECRETS_DIR
      value: /run/secrets/kenwerk
    - name: KENWERK_BACKUP_INTERVAL
      value: {{ dig "interval" "4h" $backup | quote }}
    - name: KENWERK_BACKUP_KEEP
      value: {{ dig "keep" 42 $backup | int | quote }}
    - name: HOME
      value: /tmp
    {{- with .Values.extraEnv }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
  resources:
    {{- toYaml .Values.resources | nindent 4 }}
  volumeMounts:
    - name: data
      mountPath: /var/lib/kenwerk
    - name: backups
      mountPath: /backups
    - name: worker-tmp
      mountPath: /tmp
    - name: worker-secrets
      mountPath: /run/secrets/kenwerk
      readOnly: true
    - name: backup-key
      mountPath: /run/secrets/kenwerk-backup
      readOnly: true
{{- end }}

{{/* A pod of Kenwerk. Call with a dict of root, name (the component), role (the server's role, */}}
{{/* or empty for none) and worker (whether the worker runs in this pod). */}}
{{- define "kenwerk.pod" -}}
{{- $root := .root -}}
metadata:
  labels:
    app.kubernetes.io/name: kenwerk
    app.kubernetes.io/instance: {{ $root.Release.Name }}
    app.kubernetes.io/component: {{ .name }}
  {{- if and .role .worker }}
  annotations:
    # kubectl logs and kubectl exec reach the server, not the worker beside it.
    kubectl.kubernetes.io/default-container: kenwerk
  {{- end }}
spec:
  {{- if .worker }}
  # A backup that began is finished before the worker stops (spec 118, D20): wait as the systemd
  # unit does, 30 minutes, not the 30 seconds of Kubernetes.
  terminationGracePeriodSeconds: 1800
  {{- end }}
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    fsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  {{- if and .worker $root.Values.databaseInit.enabled }}
  initContainers:
    {{- include "kenwerk.databaseRole" $root | nindent 4 }}
  {{- end }}
  containers:
    {{- if .role }}
    {{- include "kenwerk.serverContainer" . | nindent 4 }}
    {{- end }}
    {{- if .worker }}
    {{- include "kenwerk.workerContainer" $root | nindent 4 }}
    {{- end }}
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: {{ include "kenwerk.claim" $root }}
    {{- if .role }}
    - name: tmp
      emptyDir: {}
    {{- include "kenwerk.serverSecrets" $root | nindent 4 }}
    {{- end }}
    {{- if .worker }}
    - name: worker-tmp
      emptyDir: {}
    - name: backups
      persistentVolumeClaim:
        claimName: {{ include "kenwerk.backupClaim" $root }}
    {{- include "kenwerk.workerSecrets" $root | nindent 4 }}
    {{- end }}
{{- end }}
