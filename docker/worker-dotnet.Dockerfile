FROM mcr.microsoft.com/dotnet/sdk:10.0 AS build

WORKDIR /src
COPY workflows/dotnet/BankingWorker.csproj ./
COPY workflows/dotnet/Tests/BankingWorker.Tests.csproj Tests/
RUN dotnet restore Tests/BankingWorker.Tests.csproj
COPY workflows/dotnet/ .
# Publish for this platform only, so the image carries one copy of the SDK's
# native library instead of one per platform.
RUN dotnet publish BankingWorker.csproj -c Release -o /app --use-current-runtime --self-contained false

# make test: build and run the tests. They download Temporal's test server and
# dev server.
FROM build AS test
RUN dotnet test Tests/BankingWorker.Tests.csproj -c Release

FROM mcr.microsoft.com/dotnet/runtime:10.0
WORKDIR /app
COPY --from=build /app .

# Run as the image's non-root app user. A numeric UID lets Kubernetes'
# runAsNonRoot check it without a lookup.
USER 1654

# The dotnet host runs the Worker in its own process, so it gets SIGTERM from
# `docker stop`. BANKING_BACKEND_URL is set in docker-compose.yml
CMD ["dotnet", "BankingWorker.dll"]
