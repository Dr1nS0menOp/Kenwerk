{{/* SPDX-License-Identifier: Apache-2.0 */}}
{{- define "kenwerk.labels" -}}
app.kubernetes.io/name: kenwerk
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}

{{- define "kenwerk.claim" -}}
{{- .Values.persistence.existingClaim | default (printf "%s-data" .Release.Name) }}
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

{{/* The pod of one role. Call with a dict of root, role and name. */}}
{{- define "kenwerk.pod" -}}
{{- $root := .root -}}
metadata:
  labels:
    app.kubernetes.io/name: kenwerk
    app.kubernetes.io/instance: {{ $root.Release.Name }}
    app.kubernetes.io/component: {{ .name }}
spec:
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    fsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  {{- if $root.Values.databaseInit.enabled }}
  initContainers:
    - name: database-role
      image: "{{ $root.Values.databaseInit.image.repository }}:{{ $root.Values.databaseInit.image.tag | default $root.Chart.AppVersion }}"
      imagePullPolicy: {{ $root.Values.image.pullPolicy }}
      args: [app-role]
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
      env:
        - name: KENWERK_DATABASE_URL_FILE
          value: /run/secrets/kenwerk/database-url
        - name: KENWERK_MIGRATE_DATABASE_URL_FILE
          value: /run/secrets/kenwerk/migrate-database-url
        - name: HOME
          value: /tmp
      resources:
        {{- toYaml $root.Values.resources | nindent 8 }}
      volumeMounts:
        - name: tmp
          mountPath: /tmp
        - name: secrets
          mountPath: /run/secrets/kenwerk
          readOnly: true
  {{- end }}
  containers:
    - name: kenwerk
      image: "{{ $root.Values.image.repository }}:{{ $root.Values.image.tag | default $root.Chart.AppVersion }}"
      imagePullPolicy: {{ $root.Values.image.pullPolicy }}
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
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
        - name: KENWERK_MIGRATE_DATABASE_URL_FILE
          value: /run/secrets/kenwerk/migrate-database-url
        - name: KENWERK_METRICS_TOKEN
          valueFrom:
            secretKeyRef:
              name: {{ $root.Values.existingSecret }}
              key: metrics-token
              optional: true
        {{- if $root.Values.pdfHelper.enabled }}
        {{- include "kenwerk.helperEnv" (dict "root" $root "name" "pdf" "prefix" "KENWERK_PDF" "section" $root.Values.pdfHelper) | nindent 8 }}
        {{- end }}
        {{- if $root.Values.officeHelper.enabled }}
        {{- include "kenwerk.helperEnv" (dict "root" $root "name" "office" "prefix" "KENWERK_OFFICE" "section" $root.Values.officeHelper) | nindent 8 }}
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
        {{- toYaml . | nindent 8 }}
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
        {{- toYaml $root.Values.resources | nindent 8 }}
      volumeMounts:
        - name: data
          mountPath: /var/lib/kenwerk
        - name: tmp
          mountPath: /tmp
        - name: secrets
          mountPath: /run/secrets/kenwerk
          readOnly: true
  volumes:
    - name: tmp
      emptyDir: {}
    - name: data
      persistentVolumeClaim:
        claimName: {{ include "kenwerk.claim" $root }}
    - name: secrets
      secret:
        secretName: {{ $root.Values.existingSecret }}
{{- end }}
