# Build the executable binary for Simple Library from our Go source code.
FROM golang:1.20-alpine as build
WORKDIR /app
COPY . .
# RUN go mod download
# RUN go mod verify
RUN CGO_ENABLED=0 GOOS=linux go build -o /simplelibrary .

# Copy the SimpleLibrary app to our base image.
FROM gcr.io/distroless/static-debian12
COPY --from=build /simplelibrary .

# Run the Simple Library app.
EXPOSE 8080
CMD ["./simplelibrary"]