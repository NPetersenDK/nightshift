{{- define "nightshift.image" -}}
{{- printf "%s/%s:%s" .Values.image.registry .Values.image.repository (required "image.tag is required" .Values.image.tag) -}}
{{- end -}}

{{- define "nightshift.labels" -}}
app.kubernetes.io/part-of: nightshift
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
