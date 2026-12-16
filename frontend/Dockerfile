# Static build served by nginx. API and Keycloak URLs are baked in at build time (Vite env), so the
# values passed as build args must be the URLs the BROWSER uses (not Docker-internal names).
#   docker build -t ijazah-frontend \
#     --build-arg VITE_API_URL=http://localhost:8080/api/v1 \
#     --build-arg VITE_OIDC_AUTHORITY=http://localhost:8180/realms/ijazah \
#     --build-arg VITE_OIDC_CLIENT_ID=frontend .
# Build context: frontend/ (its .dockerignore drops node_modules, dist, mock and .env files).
FROM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
ARG VITE_API_URL=http://localhost:8080/api/v1
ARG VITE_OIDC_AUTHORITY=http://localhost:8180/realms/ijazah
ARG VITE_OIDC_CLIENT_ID=frontend
ENV VITE_API_URL=$VITE_API_URL \
    VITE_OIDC_AUTHORITY=$VITE_OIDC_AUTHORITY \
    VITE_OIDC_CLIENT_ID=$VITE_OIDC_CLIENT_ID
# `npm run build` = tsc type check + vite build -> /app/dist
RUN npm run build

FROM nginx:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=6 CMD wget -qO- http://127.0.0.1/healthz || exit 1
