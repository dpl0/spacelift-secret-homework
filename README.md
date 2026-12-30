Hey there! Hope you'll have at least as much fun with this exercise, as we had designing it 😄

Your starting point is a local Docker daemon with multiple self-contained [RustFS](https://docs.rustfs.com) Object Storage instances.
They can be identified by having amazin-object-storage-node in their container name.
Each of them listens on port 9000.
They have access keys and secret keys configured through Docker using environment variables (`RUSTFS_ACCESS_KEY` and `RUSTFS_SECRET_KEY`).
You can assume that the set of RustFS instances doesn't change in a "test scenario", though you shouldn't assume any constant number of them existing.

As your task you'll be creating a simple **stateless** distributed Object Storage Gateway, listening on HTTP port 3000.
As its main functionality it should offer two endpoints:

- **PUT** _/object/{id}_ - The request body should be used as the object body. If the file already exists, you should either overwrite it, or return an error, your choice.
- **GET** _/object/{id}_ - Should respond with the object body, or return code 404 if it doesn't exist.

When handling a `get` or `put` request, you should consistently (wrt the ID) choose one of the RustFS instances and use it to serve the request.
You should use varying RustFS instances depending on the ID.

The IDs are alphanumeric, up to 32 characters.

The container your app runs in will have /var/run/docker.sock mounted and will share a docker network with the RustFS instances.
Any information about the RustFS instances (such as the IP address, or the access/secret keys) should be read dynamically from the local Docker daemon.

You should use the [Docker client library](https://github.com/moby/moby/tree/master/client) to discover the RustFS nodes,
the [AWS Go SDK](https://docs.rustfs.com/en/developer/sdk/go) for accessing the RustFS nodes (RustFS is S3-compatible),
as well as any other libraries you may deem necessary or useful (within reason).
i.e. you can use the [Gorrila Mux](https://github.com/gorilla/mux) library as an HTTP router,
but feel free to use a different one or even just the standard library.

You should implement proper error handling. (the app shouldn't instantly crash if something doesn't work)

There's a docker-compose.yml file included you can use as a starting point. The comments there contain some tips.
Feel free to modify the docker-compose.yml file, as well as the Dockerfile, as you see fit.

The project should work out of the box using

```
docker compose up --build
```

Good luck!

## Running

```sh
docker compose up --build
```

The gateway listens on port 3000:

```sh
curl -X PUT --data-binary 'hello' localhost:3000/object/foo
curl localhost:3000/object/foo
```

If your Docker socket is not at `/var/run/docker.sock` (e.g. OrbStack), set `DOCKER_SOCKET` (see `docker-compose.yml`).

## Testing

```sh
go test ./...
```

Unit tests cover ID validation, node selection, handler input checks, and discovery/error helpers. They need no Docker or network.

## Design notes & tradeoffs

- **Routing:** rendezvous hashing (SHA-256 of node name + object ID, highest score wins). Stateless and deterministic, spreads objects across nodes, and remaps only ~1/N of keys if a node is added or removed. No data migration: objects on a removed node are not moved or replicated.
- **No external state:** the gateway keeps nothing beyond RustFS and can be restarted freely.
- **Discovery:** nodes, IPs and credentials are read from the Docker socket at startup. No configuration needed, but membership is fixed at startup — nodes going down or joining later are not handled.
- **Startup:** blocks with exponential backoff until nodes are discoverable and the `objects` bucket exists on every node. Avoids 502s from half-ready nodes, but the gateway serves nothing until all nodes are ready.
- **Semantics:** PUT overwrites existing objects; invalid IDs return 400, missing objects 404, upstream failures 502. No replication or extra durability.
- **PUT bodies:** read fully into memory before upload; GET is streamed. Simple, but large uploads are memory-bound.
- **Failure modes:**
  - A frozen node blocks requests indefinitely (no upstream timeout).
  - A node dying mid-GET can return a 200 with a truncated body.
  - Stopping the gateway mid-request cuts off in-flight requests.
