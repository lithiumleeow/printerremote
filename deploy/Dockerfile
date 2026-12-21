FROM scratch
ARG TARGETARCH
COPY --chmod=0555 bin/relay-${TARGETARCH} /relay
COPY --chown=65532:65532 --chmod=0700 empty/ /data/
USER 65532:65532
ENV DATA_DIR=/data
EXPOSE 8080
HEALTHCHECK --interval=20s --timeout=5s --start-period=5s CMD ["/relay", "healthcheck"]
ENTRYPOINT ["/relay"]
