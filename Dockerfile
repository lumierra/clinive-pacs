# --- build ---
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bridge ./cmd/bridge

# --- viewer OHIF resmi (dipin per digest supaya build selalu sama) ---
FROM ohif/app@sha256:1e9474b8183ad66e5cc1f6bda2ba10796bae4f86b64a70d224693029b5d9a875 AS ohif

# --- runtime: Debian + DCMTK ---
FROM debian:bookworm-slim
# python3-venv: server MPPS (pynetdicom; DCMTK tidak punya MPPS SCP) · xorriso: image CD pasien
RUN apt-get update \
 && apt-get install -y --no-install-recommends dcmtk tzdata ca-certificates python3 python3-venv xorriso \
 && python3 -m venv /opt/mpps \
 && /opt/mpps/bin/pip install --no-cache-dir pynetdicom==3.0.4 pydicom==3.0.2 \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 1000 --home /data bridge \
 && mkdir -p /data /etc/bridge && chown bridge /data
COPY --from=build /out/bridge /usr/local/bin/bridge
COPY pemeriksaan.json /etc/bridge/pemeriksaan.json
COPY mpps/mpps_scp.py /app/mpps_scp.py
# app-config.js dibuat dinamis oleh bridge, jadi bawaan OHIF dibuang
COPY --from=ohif /usr/share/nginx/html /ohif
RUN rm -f /ohif/app-config.js /ohif/app-config.js.gz
ENV TZ=Asia/Jakarta \
    BRIDGE_DATA_DIR=/data \
    BRIDGE_KATALOG=/etc/bridge/pemeriksaan.json \
    BRIDGE_HTTP_ADDR=:8080 \
    BRIDGE_VIEWER_ADDR=:8081 \
    BRIDGE_OHIF_DIR=/ohif \
    BRIDGE_MPPS_PYTHON=/opt/mpps/bin/python \
    BRIDGE_MPPS_SCRIPT=/app/mpps_scp.py
USER bridge
VOLUME /data
EXPOSE 8080 8081 11112 11113 11114
HEALTHCHECK --interval=30s --timeout=5s CMD echoscu -q -aet HEALTHCHECK -aec "${BRIDGE_AE_TITLE:-BRIDGE}" localhost "${BRIDGE_STORE_PORT:-11112}" && echoscu -q -aet HEALTHCHECK -aec "${BRIDGE_AE_TITLE:-BRIDGE}" localhost "${BRIDGE_WORKLIST_PORT:-11113}" || exit 1
ENTRYPOINT ["bridge"]
CMD ["serve"]
