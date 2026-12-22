package main

// The syscall package lacks SYS_SENDMMSG on amd64.
const sysSendmmsg = 307
