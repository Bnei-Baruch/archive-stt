FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG PRE_RELEASE=""
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/Bnei-Baruch/archive-stt/version.PreRelease=${PRE_RELEASE}" -o /archive-stt . && \
    mkdir /empty

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /archive-stt /archive-stt
# a static ffmpeg: the server decodes lessons marked "(מוקלט מתאריך …)" and the lesson they play (package recorded)
COPY --from=mwader/static-ffmpeg:9.1-1 /ffmpeg /usr/local/bin/ffmpeg
# the database's dir and its copies' are volumes: owned by the user the container runs as, so a new volume gets
# that owner (the words and align files: ARCHIVE_STT_FILES_DIR, a dir of a volume the deploy prepares, archive-docker)
COPY --from=build --chown=65532:65532 /empty /db
COPY --from=build --chown=65532:65532 /empty /backup
ENV ARCHIVE_STT_DATA_DIR=/db ARCHIVE_STT_SERVER_BIND_ADDRESS=:8770
VOLUME /db /backup
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --start-interval=2s CMD ["/archive-stt", "health"]
ENTRYPOINT ["/archive-stt"]
CMD ["server"]
