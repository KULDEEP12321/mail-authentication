# Accessing Kuldeep over a private network

Use this for access from a trusted home or office network. Give the computer running Kuldeep a fixed private address (a DHCP reservation in your router works), then set these environment variables where you configure Kuldeep, using that computer's address. For the [Linux service](./linux-service.md), put them in `/etc/kuldeep.env`:

```sh
KULDEEP_ADDR=0.0.0.0:8090
KULDEEP_BASE_URL=http://192.168.1.50:8090
KULDEEP_AUTH_MODE=personal
KULDEEP_ALLOW_INSECURE_LAN=true
```

On Linux, `ip -4 addr show` shows the computer's address. Keep `KULDEEP_AUTH_MODE=managed` if you already use managed mode. Restart Kuldeep after changing its settings; it logs a warning at startup while plain HTTP is allowed. For Docker, also publish the port to the LAN as described in the [Docker setup](./setup.md#docker).

Optionally, limit which devices can reach Kuldeep with `KULDEEP_ALLOWED_CIDRS`. List loopback and your network's range, which `ip -4 addr show` shows as the size after the slash (usually `/24`):

```sh
KULDEEP_ALLOWED_CIDRS=127.0.0.0/8,::1/128,192.168.1.0/24
```

Devices outside the list get `client network is not allowed`.

Things to know:

- Sign-in cookies travel unencrypted on your network, and passkeys don't work over plain HTTP.
- Open Kuldeep at exactly the address in `KULDEEP_BASE_URL`. Kuldeep refuses requests addressed to any other host name.
- Connecting Gmail with Google sign-in doesn't work here, because Google won't redirect to a plain-HTTP private address. Use an app password instead (see [Gmail with an app password](./gmail.md#gmail-with-an-app-password)) or configure [HTTPS with Tailscale](./tailscale.md) or another HTTPS reverse proxy.
- **Reaching it over a VPN.** If you set `KULDEEP_ALLOWED_CIDRS` and connect to your home network through a VPN such as WireGuard, your device gets an address in the VPN's own range, which the list doesn't include. Add the VPN's range to `KULDEEP_ALLOWED_CIDRS`. It's shown in your VPN client (the tunnel's **Address**) or in your router's VPN server settings.
- Don't forward port 8090 on your router.

For encrypted browser access, follow [HTTPS with Tailscale](./tailscale.md) or the [deployment precautions](./setup.md#deployment-precautions).
