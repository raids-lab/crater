FROM scratch
ARG TARGETARCH
COPY build/device-agent-${TARGETARCH} /device-agent
ENTRYPOINT ["/device-agent"]
