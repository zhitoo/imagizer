# Stage 1: Build the Go application
FROM mirror2.chabokan.net/golang:1.25-alpine

RUN apk add --no-cache gcc musl-dev libwebp-dev
ENV CGO_ENABLED=1

WORKDIR /app

#RUN go mod download
COPY . .
# RUN go env -w GOPROXY=https://go.devneeds.ir,direct
# RUN go env -w GOSUMDB="sum.golang.org https://go-sum.devneeds.ir"
# RUN GOSUMDB=off go mod tidy
RUN go build -mod=vendor -o app ./src/cmd/main.go

EXPOSE 8080

CMD ["sh", "-c", "./app"]
