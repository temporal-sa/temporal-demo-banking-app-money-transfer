FROM ghcr.io/roadrunner-server/roadrunner:3.5.0 AS roadrunner
FROM composer:2.11.4 AS composer

# Alpine's PHP 8.4 packages, so the test stage gets the gRPC extension the
# Temporal client needs without compiling it.
FROM alpine:3.23.8 AS base
RUN apk add --no-cache php84 php84-ctype php84-curl php84-iconv php84-mbstring php84-openssl \
        php84-pcntl php84-phar php84-posix php84-sockets php84-tokenizer \
    && ln -s /usr/bin/php84 /usr/local/bin/php
COPY --from=roadrunner /usr/bin/rr /usr/local/bin/rr
WORKDIR /app

FROM base AS vendor
COPY --from=composer /usr/bin/composer /usr/local/bin/composer
COPY workflows/php/composer.json workflows/php/composer.lock ./
RUN composer install --no-dev --no-scripts --no-autoloader --no-interaction --prefer-dist
COPY workflows/php/src/ src/
RUN composer dump-autoload --no-dev --classmap-authoritative

# make test: the Worker's tests, with the test packages, Temporal's test server
# and the gRPC extension for the Temporal client.
FROM base AS test
ARG TARGETARCH
# gcompat runs the test server's glibc build on Alpine. bcmath lets protobuf
# read the saved histories' JSON.
RUN apk add --no-cache php84-pecl-grpc php84-bcmath php84-dom php84-xml php84-xmlwriter php84-simplexml \
        gcompat libstdc++ curl
# The download is checked against the checksum of each architecture's file.
RUN case "${TARGETARCH}" in \
        amd64) sum=ccef8814fe9207483ffd21db3588455f85f5cbf47b53c43e66e87d7afd0fd334 ;; \
        arm64) sum=59394bb97827df1f34be0a12000ddc76e20ac9c1a8a494a6999a4369047985ab ;; \
        *) echo "No test server checksum for ${TARGETARCH}" >&2; exit 1 ;; \
    esac \
    && curl -fsSL -o /tmp/test-server.tar.gz \
        "https://github.com/temporalio/sdk-java/releases/download/v1.42.0/temporal-test-server_1.42.0_linux_${TARGETARCH}.tar.gz" \
    && echo "${sum}  /tmp/test-server.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/test-server.tar.gz --strip-components=1 -C /app \
    && rm /tmp/test-server.tar.gz
COPY --from=composer /usr/bin/composer /usr/local/bin/composer
COPY workflows/php/composer.json workflows/php/composer.lock ./
RUN composer install --no-scripts --no-autoloader --no-interaction --prefer-dist
COPY workflows/php/ .
RUN composer dump-autoload && vendor/bin/phpunit

FROM base
# Only what the Worker runs: no tests or saved histories.
COPY --from=vendor /app/vendor/ vendor/
COPY workflows/php/.rr.yaml workflows/php/.rr.bug.yaml workflows/php/serve.php workflows/php/worker.php \
    workflows/php/bug_workers.php ./
COPY workflows/php/src/ src/

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
RUN adduser -D -H -u 10001 worker
USER 10001

# serve.php adds the TLS settings for Temporal Cloud, then RoadRunner replaces
# it in the same process, so RoadRunner gets SIGTERM from `docker stop`. It
# stops the main Worker and bug_workers.php, which stops the Bug in Workflow
# Workers. BANKING_BACKEND_URL is set in docker-compose.yml
CMD ["php", "serve.php"]
