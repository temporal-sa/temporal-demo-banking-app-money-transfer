FROM gradle:9.9.4-jdk25 AS build
WORKDIR /app
COPY workflows/java/ .
RUN gradle installDist --no-daemon

# make test: the Workflow, Activity and Bug in Workflow Worker tests.
FROM build AS test
RUN gradle test --no-daemon

FROM eclipse-temurin:25.0.5.1_2-jre
COPY --from=build /app/build/install/worker /app
# Run as a non-root user. A numeric UID lets Kubernetes' runAsNonRoot check it
# without a lookup.
RUN useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin app
USER 10001
CMD ["/app/bin/worker"]
