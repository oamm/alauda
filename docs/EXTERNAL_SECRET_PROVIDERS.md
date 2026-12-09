# Proveedores externos para Health Checks

Core admite tres fuentes complementarias de evidencia. Los checks existentes siguen usando su configuración credentialless. Un check de instancia con objetivo `OperationalHealth` puede utilizar referencias externas aprobadas. Los reportes de aplicaciones mantienen su identidad, caducidad y observaciones independientes.

## Grupos reutilizables y consumo autorizado
El flujo recomendado es **Secret providers → Secret groups → Health check**. El grupo contiene alias y ubicaciones; el binding del check autoriza el consumidor, entorno, operación, destino y TLS exactos. La prueba de secretos es independiente del consumidor y devuelve únicamente una máscara generada por el servidor. Los perfiles y referencias heredados mantienen sus límites existentes; los pasos de desarrollo siguientes describen esa compatibilidad. Consulte [modelo, migración y garantías](SECRET_GROUPS_STATUS_COMPOSITION.md).

## Configurar Infisical desde Settings

Alauda inicia con SQLite o PostgreSQL sin configurar Infisical. Abra **Settings → Secret providers → Add provider** y mantenga **Configure credentials**. El alta o reemplazo no requiere un perfil, variables de Infisical, cambios a YAML ni reiniciar Core. La regla de red y el alcance se aplican en caliente.

1. En **Network → Network policies**, autorice el hostname o IP exacto y el puerto con una regla **Allow** de **Secret provider HTTPS**, para el entorno Alauda o el alcance **Global**, con ejecutor **Core**, con **All services**. El destino debe estar dentro de los límites existentes del despliegue. Una política general de Allow no autoriza este tráfico.
2. Escriba el origen HTTPS autorizado y seleccione **Universal Auth** (Client ID y Client Secret) o **Token Auth** (access token). Introduzca el ID del proyecto y asocie explícitamente cada ID de entorno de Alauda con su identificador de Infisical. Autorice la conexión en cada entorno. Core cifra las credenciales antes de guardarlas y vincula el cifrado al proveedor, origen, método y alcance. **Security → Credential management** muestra el estado de la clave.
3. Ejecute **Test connection** y guarde. Universal Auth verifica el login. Token Auth verifica conectividad HTTPS sin enviar el token. La lectura de un secreto y su autorización requieren una referencia individual aprobada y un ejecutor compatible. El registro y los tests de conexión están disponibles sin habilitar la resolución de secretos en Core.
4. En **Secret references**, configure una referencia a un secreto concreto y apruebe su destino. **Test access** y los health checks autenticados siguen sujetos al modo de resolución aislado descrito abajo. Al reemplazar credenciales, vuelva a aprobar las referencias y vincule de nuevo los checks afectados.

Si la política de red impide la conexión, Core identifica los entornos afectados en `blockedEnvironmentIds` al probar y en `errors.blockedEnvironmentIds` al guardar. El editor conserva el borrador al abrir **Review network policies** en otra pestaña. Los identificadores corresponden a las asociaciones evaluadas para ese proveedor.

## Actualización de proveedores existentes

La migración 041 actualiza los documentos en una transacción en SQLite y PostgreSQL. Conserva los ID, revisiones, credenciales cifradas, verificaciones, aprobaciones y vínculos a checks. Cada asociación conserva su entorno de Alauda. Si el proveedor antiguo delegaba el entorno remoto a las referencias, la migración usa el identificador explícito de esas referencias. Si no hay referencias ni identificador remoto, complete la asociación antes de utilizarla. Si las referencias de un mismo entorno local apuntan a varios entornos remotos, la migración se revierte e identifica al proveedor. Con la versión anterior, separe esas referencias entre proveedores independientes y vuelva a aprobar y vincular los checks afectados antes de reintentar.

El límite de carpeta anterior sigue vigente aunque el formulario ya no lo edite. Los límites de carpeta del perfil de despliegue se comprueban también en cada referencia. La API acepta la asociación antigua de un solo entorno si incluye el identificador remoto. Para modificar un proveedor compartido envíe `environmentMappings`, con `environmentId` y `providerEnvironment` en cada fila. Las referencias pueden omitir `projectId` y `providerEnvironment`: Core los obtiene de la asociación y rechaza los valores incompatibles. Actualice todas las réplicas antes de administrar proveedores compartidos.

## Configuración avanzada de despliegue

### 1. Requisitos de seguridad

La resolución requiere un Core aislado para pruebas con `server.devMode: true`, `auth.enabled: true` y `secretProviders.enableDevelopmentResolution: true`. Es el mismo requisito para un contenedor y para cualquier otro despliegue. Core en producción puede guardar y verificar la autenticación de una conexión registrada desde Settings. Las referencias antiguas conservan su restricción de desarrollo. Los grupos reutilizables con proveedores administrados por la aplicación permiten verificación y checks autenticados en Core con TLS nativo, custodia válida y un binding autorizado explícitamente por un administrador global.

- Cree una Machine Identity dedicada a la monitorización. **Universal Auth** usa el Client ID y el Client Secret. **Token Auth** usa un access token emitido para esa identidad. Conceda lectura de los secretos concretos en el proyecto, entorno y rutas necesarios. [Universal Auth de Infisical](https://infisical.com/docs/documentation/platform/identities/universal-auth) · [Token Auth de Infisical](https://infisical.com/docs/documentation/platform/identities/token-auth)
- Configure el origen HTTPS exacto de Infisical Cloud o de su instalación self-hosted, con el puerto si corresponde. Use un origen sin credenciales, ruta, query ni barra final. Core valida la identidad y la cadena del certificado y rechaza redirecciones. Para una CA privada de Infisical, incorpórela al almacén de confianza del proceso Core. `health.tlsRootCAFile` configura los checks del servicio monitorizado.
- Mantenga el proveedor dentro de los límites de red y puerto del despliegue. En **Network → Network policies**, autorice **Secret provider HTTPS** para el hostname, puerto, entorno Alauda y ejecutor **Core**, con **All services**. Autorice por separado el servicio monitorizado con su protocolo y destino. Los bloqueos del despliegue y las reglas Deny siguen vigentes.
- **Configure credentials** requiere HTTPS de confianza hasta el listener nativo de Core y una clave de custodia válida. Si utiliza un proxy, configure passthrough TLS o HTTPS verificado entre el proxy y Core. Una solicitud HTTP en Core carece del transporte exigido aunque el navegador use HTTPS.

### 2. Configuración de Core

Mezcle los bloques en el YAML que ya carga Core mediante `--config` o `REGISTRY_CONFIG`. Añada cada perfil a `secretProviders.authenticationProfiles` sin duplicar claves YAML ni identificadores de perfil. Las variables y flags existentes pueden prevalecer sobre el YAML. [Precedencia de configuración](CONFIGURATION.md)

Este ejemplo autoriza credenciales suministradas por el despliegue. Sustituya los valores entre ángulos, confirme el origen de su cuenta de Infisical y adapte la ruta `/monitoring`. El ID del entorno Alauda y el slug del entorno Infisical representan ámbitos distintos. Las cuatro listas de alcance son opcionales en perfiles administrados. Defínalas para limitar el acceso a los recursos necesarios.

```yaml
server:
  devMode: true
auth:
  enabled: true
secretProviders:
  enableDevelopmentResolution: true
  authenticationProfiles:
    - id: infisical-deployment
      type: Infisical
      authenticationMethod: UniversalAuth
      allowedProviderUrl: https://app.infisical.com
      clientIdEnvironmentVariable: ALAUDA_INFISICAL_DEV_CLIENT_ID
      clientSecretEnvironmentVariable: ALAUDA_INFISICAL_DEV_CLIENT_SECRET
      allowedEnvironments: ["<alauda-environment-id>"]
      allowedProjects: ["<infisical-project-id>"]
      allowedProviderEnvironments: ["<infisical-environment-slug>"]
      allowedSecretPaths: ["/monitoring"]
```

Para Token Auth administrado, use `authenticationMethod: TokenAuth` y `accessTokenEnvironmentVariable: ALAUDA_INFISICAL_DEV_ACCESS_TOKEN` en lugar de las dos referencias de Universal Auth. Si configura ambos métodos, utilice un ID distinto para cada perfil. Los nombres de las variables de credenciales comienzan por `ALAUDA_INFISICAL_` y su sufijo contiene de 1 a 80 caracteres entre `A-Z`, `0-9` y `_`.

Para imponer límites adicionales desde el despliegue, declare una conexión bajo `applicationCredentials.connections` con las cuatro listas de alcance. Estas conexiones y los perfiles heredados con `direct: true` conservan sus restricciones y deshabilitan el alta de orígenes desde Settings fuera de esos límites. Conserve el ID de cada conexión para preservar la política y el acceso a credenciales ya cifradas.

```yaml
server:
  devMode: true
  tlsCert: "<core-certificate-path>"
  tlsKey: "<core-private-key-path>"
auth:
  enabled: true
secretProviders:
  enableDevelopmentResolution: true
  applicationCredentials:
    connections:
      - id: infisical-monitoring
        allowedProviderUrl: https://app.infisical.com
        allowedEnvironments: ["<alauda-environment-id>"]
        allowedProjects: ["<infisical-project-id>"]
        allowedProviderEnvironments: ["<infisical-environment-slug>"]
        allowedSecretPaths: ["/monitoring"]
```

**Security → Credential management** muestra la política efectiva. La opción de registro inicia habilitada cuando se cumplen el alcance, HTTPS y custodia. `applicationCredentials.allowRegistration: false` impone una prohibición de despliegue. El control en Security puede restringir registro y reemplazo en caliente. Ambos controles conservan el uso de credenciales existentes dentro de los límites vigentes. La configuración de conexiones y archivos de claves se lee al iniciar Core. El alta y el reemplazo que usan una conexión autorizada se aplican sin reinicio.

### 3. Variables de entorno

Suministre los valores al proceso Core mediante el mecanismo protegido de su despliegue. Los nombres de las tres variables de credenciales administradas son ejemplos configurables. Core lee sus valores del entorno. Un archivo montado puede entregar el YAML con las referencias a estas variables.

| Variable | Formato y propósito | Sensibilidad | Requisito |
| --- | --- | --- | --- |
| `REGISTRY_CONFIG` | Ruta al archivo YAML desde Core. En un contenedor, use la ruta dentro del contenedor. | Configuración sin valores secretos | Opcional si `--config` ya selecciona el archivo o se utiliza el `config.yaml` predeterminado. |
| `ALAUDA_INFISICAL_DEV_CLIENT_ID` | Client ID emitido por Universal Auth, como valor individual. | Tratar como credencial | Obligatoria para el ejemplo de Universal Auth administrado. |
| `ALAUDA_INFISICAL_DEV_CLIENT_SECRET` | Client Secret emitido por Universal Auth. | Secreto | Obligatoria para el ejemplo de Universal Auth administrado. |
| `ALAUDA_INFISICAL_DEV_ACCESS_TOKEN` | Token de la Machine Identity emitido por Infisical, sin espacios ni saltos de línea. | Secreto | Obligatoria para el ejemplo de Token Auth administrado. |
| `ALAUDA_INFISICAL_CUSTODY_KEY` | Clave aleatoria de 32 bytes, codificada en Base64 estándar. | Clave de cifrado | Fuente opcional heredada; se usa si no hay `applicationCredentials.keyFile`. Un valor inválido bloquea la custodia. |

Proteja los valores de las credenciales y la clave de custodia. Manténgalos fuera del YAML, repositorio, historial de comandos, logs y backups de la base de datos. En Docker, restrinja el acceso al daemon y a los metadatos del contenedor. La clave de custodia protege las credenciales de la Machine Identity con AES-256-GCM. Conserve una copia protegida de la clave por separado. La restauración requiere la clave original y la autorización de despliegue compatible. Core puede descifrar las credenciales si tiene acceso a la clave. Los valores recuperados de los secretos monitorizados no se guardan en la base.

#### Encryption key files

Core prefers `secretProviders.applicationCredentials.keyFile`, then the legacy environment key, then an automatically managed key. An invalid higher-priority source blocks custody. Supply a deployment-managed key as a single standard Base64 value encoding 32 cryptographically random bytes. A protected file mount can persist across image upgrades and can be read-only. On Unix use mode `0400` or `0600`, or `0440` with a dedicated group. On Windows restrict ACL access to the Core account, SYSTEM and Administrators. Use a different key from the Agent CA custody key.

Automatic custody uses `applicationCredentials.automaticKeyFile` or `security/infisical-custody.key` next to the configured Core data path. With the default Docker data volume this is `/data/security/infisical-custody.key`. Preserve that volume even when PostgreSQL holds the database. The database stores a safe identifier to detect a replaced or missing automatic key. Core initializes a key only when native HTTPS and the registration policy permit it and no prior key or encrypted records exist. All replicas sharing one database need the same primary and previous keys. Use a deployment-managed key supplied identically to every replica for that setup.

### 4. Aplicar la configuración

Core carga los perfiles, los límites, TLS y la clave de custodia al iniciar. Aplique los cambios a todas las instancias Core antes de usar los perfiles actualizados.

#### Docker standalone

1. Actualice el YAML de Alauda en el montaje existente. Si incorpora un montaje, apunte `REGISTRY_CONFIG` a la ruta interna y use acceso de solo lectura para el YAML y los archivos TLS.
2. Si solo cambió el contenido del YAML montado, reinicie el contenedor existente. Si cambian las variables, los montajes u otras opciones del contenedor, recréelo con la misma imagen publicada y la configuración existente. Un reinicio reutiliza las variables con las que se creó el contenedor. [Docker container restart](https://docs.docker.com/reference/cli/docker/container/restart/) · [Docker container run](https://docs.docker.com/reference/cli/docker/container/run/)
3. Antes de recrear, haga un respaldo y preserve cualquier dato que resida solo en la capa escribible del contenedor. Vuelva a conectar el mismo volumen o bind mount de datos, o la misma base externa, y conserve redes, puertos, política de reinicio y demás opciones. La imagen oficial usa `/data` para SQLite por defecto.
4. Si habilita TLS nativo en Core, actualice clientes, proxy y comprobaciones de salud externas para utilizar HTTPS de confianza. Monte el key file de solo lectura para custodia administrada por el despliegue, o conserve el volumen persistente de Core para custodia automática. [TLS del servidor](SERVER_TLS.md)

#### Docker Compose

Actualice el YAML montado y las variables protegidas del servicio Core en su configuración Compose existente. Reinicie el servicio si solo cambió el contenido del YAML. Si cambian variables o propiedades del contenedor, ejecute `docker compose up -d --no-deps --no-build <servicio-core>` desde su proyecto habitual y sustituya `<servicio-core>` por el nombre del servicio. Conserve la imagen publicada, los volúmenes, las redes y los puertos del despliegue. [Docker Compose up](https://docs.docker.com/reference/cli/docker/compose/up/)

#### Kubernetes

Mount the YAML and a Kubernetes Secret volume in the existing Core workload. Point `applicationCredentials.keyFile` at the projected file. Choose `defaultMode: 0400` when the Core account owns the file or `0440` with a dedicated readable group. Keep the key accessible only to the Core workload. Roll out all replicas with the same key settings after a custody change. With ingress termination, use verified TLS upstream or TLS passthrough so Core receives HTTPS. Keep the existing database or persistent volume.

#### Otros despliegues

Actualice el YAML y el entorno con su gestor actual y reinicie el proceso Core para aplicar ambos. Preserve el mismo almacenamiento y las opciones existentes. Los scripts del repositorio son utilidades de desarrollo local. [Desarrollo local](DEVELOPMENT.md#local-infisical-development)

### 5. Registrar y verificar el proveedor

1. Abra **Settings → Secret providers → Add provider**. Para **Use deployment credentials**, seleccione el perfil cargado. Para **Configure credentials**, elija el método autorizado e ingrese el Client ID y Client Secret o el access token en el formulario HTTPS. Seleccione el proyecto y sus asociaciones de entornos.
2. Ejecute **Test connection** y guarde el proveedor. Universal Auth verifica el login sin leer secretos. Token Auth verifica HTTPS con `GET /api/status` sin enviar el token. La autenticación y el acceso de ese token se comprueban con una referencia individual aprobada.
3. En **Secret references**, guarde la referencia al secreto individual, haga aprobar el binding del destino y ejecute **Test access**. Solo después asigne las referencias al check. El adaptador lee por nombre y deshabilita imports y expansión de referencias. [Login de Universal Auth](https://infisical.com/docs/api-reference/endpoints/universal-auth/login) · [Lectura individual](https://infisical.com/docs/api-reference/endpoints/secrets/read)

Registrar el proveedor, reemplazar credenciales directas, aprobar bindings y cambiar referencias son operaciones en caliente. Un cambio de método, origen o alcance exige credenciales nuevas. Una edición sin reemplazo conserva el cifrado existente. Cambiar la revisión del proveedor requiere volver a aprobar los bindings afectados. Reemplace manualmente los tokens vencidos o revocados. Para retirar credenciales, deshabilite el proveedor y confirme **Remove credentials**, o cambie a un perfil de despliegue válido. Las referencias y los checks se conservan.

### Key backup, recovery and rotation

Back up the key separately from the database. Protect the backup and record the corresponding key version and trusted connection configuration. A disk snapshot of the entire Core volume may also contain the automatic key. Treat it as a key backup. Restoring a database without its original key preserves ciphertext and reports **Recovery required**, while unrelated registry operations remain available. Restore the matching key and restart Core, or provision a new `keyFile` explicitly and replace the affected credentials using their authorized scopes. If compromise is suspected, revoke the old Machine Identity credentials in Infisical as well. Encryption at rest cannot protect credentials from a compromised Core with access to the key.

Use a maintenance window for key rotation. Stop or quiesce every Core sharing the database and take a protected database backup and separate backups of both keys. Provision the new protected file as `keyFile` and the original protected file as `previousKeyFile`. Start Core with the same two files on every replica and confirm the key version in Security. Replace each stored credential through its normal verification and replacement workflow. Reapprove affected references and verify representative checks. The previous key remains eligible for reads while records are migrated. If interrupted, resume with the same two keys and use **Key rotation** to identify whether previous-key records remain. Keep both keys until that count and the unavailable count are zero. Remove the previous key from deployed configuration and restart Core. Retain the matching protected backups for the recovery period. When rolling back after any writes under the new key, keep both keys or restore the matching database backup. Online key rotation is unavailable.

## Ejemplo de Redis con TLS

1. En **Settings → Secret providers**, registre la conexión con el perfil del despliegue. Especifique el proyecto y asocie el entorno de Alauda con el identificador de Infisical. La URL se hereda del perfil. **Test connection** valida Universal Auth y registra las etapas verificadas. El alcance de lectura queda sin verificar hasta una prueba explícita de una referencia aprobada. El estado de verificación en la tabla caduca tras cinco minutos.
2. En **Secret references**, cree una referencia de tipo **credential** al password del usuario de monitorización. Seleccione el proveedor y el entorno de Alauda asociado a `dev`. Introduzca la carpeta `/monitoring/redis` y el nombre `REDIS_MONITOR_PASSWORD`.
3. Seleccione el servicio Alauda, **Redis · AUTH and PING**, el hostname exacto y el puerto del listener TLS. Si Redis utiliza un usuario ACL específico, registre otra referencia de tipo **username** para el mismo destino.
4. Un administrador con `secrets.bindings.approve` revisa los datos y selecciona **Approve destination binding** para cada referencia. **Test access** comprueba la lectura de una referencia aprobada y devuelve un código de resultado.
5. En un Health Check de **instancia**, seleccione **Redis**, el endpoint registrado, **Verified TLS**, **Operational health** y **External secret provider**. Seleccione las referencias aprobadas. **Test check** utiliza el borrador y **Save changes** vincula la configuración persistente. Durante el guardado, una configuración externa sin vinculación válida queda bloqueada.
6. Una ejecución satisfactoria registra TCP, TLS, autenticación, PONG y salud operacional `Healthy`. Un password rechazado produce `CredentialRejected`. Un fallo de Infisical produce un diagnóstico del proveedor y salud operacional `Unknown`. Verifique las etapas registradas para conocer la evidencia de red disponible.

La rotación del valor en Infisical se refleja en la siguiente lectura. Un cambio de ubicación, destino, alcance, perfil o revisión del proveedor exige revisar la aprobación y volver a vincular los checks afectados. Al modificar una configuración guardada de check se comprueba también su versión persistida. La eliminación de un proveedor o referencia en uso devuelve conflicto. El menú de detalles muestra usos y auditoría reciente.

## Operaciones y límites de confianza

| Adaptador | Operación autenticada | Transporte |
| --- | --- | --- |
| Redis | AUTH con password y username opcional, seguido de PING con respuesta PONG exacta | TLS con identidad verificada |
| PostgreSQL | Negociación SSLRequest, login de usuario y consulta fija SELECT 1 | Una conexión TLS verificada dedicada, sin pool |
| HTTPS | GET al origen, puerto y path exactos. Bearer, Basic o header fijo X-API-Key | Una solicitud sobre el stream TLS verificado, sin redirects |

Una respuesta HTTPS aceptada se identifica como `CredentialedRequestAccepted` y una sesión de base de datos aceptada como `DatabaseSessionAccepted`. La configuración del servidor determina si exigió efectivamente las credenciales.

Para PostgreSQL, seleccione la base de datos en el destino de ambas referencias. Para HTTPS, configure en el check el path aprobado, el método GET y el status esperado dentro de 2xx. La ejecución autenticada restringe el tamaño de las respuestas y descarta su contenido. Los objetivos DNS, TCP, TLS y protocolo continúan sin recuperar credenciales. MySQL, SQL Server y los demás adaptadores conservan sus capacidades credentialless.

El ejecutor obtiene el destino a partir del registro Alauda, aplica la política a cada respuesta DNS y fija la IP de conexión. Establece el transporte seguro al servicio antes de resolver valores. Relee el check, el binding, ambas revisiones, el ámbito, la política y el destino registrado antes de la resolución y antes de utilizar las credenciales. Ningún actor de la interfaz elige variables de entorno, consulta SQL, plantilla de petición, body o header libre. Los secretos sólo existen temporalmente en el proceso. Los buffers controlados se limpian al terminar. El runtime de Go, TLS y los drivers pueden conservar copias temporales, por lo que los volcados de memoria deben protegerse como material sensible.

Cada perfil tiene una renovación de token concurrente como máximo, cuatro operaciones simultáneas, un límite de 16 solicitudes por segundo por proceso y un circuito que abre durante diez segundos tras tres errores transitorios. Los timeouts del proveedor son de 1 a 30 segundos y los reintentos de 0 a 2, bajo el deadline del check. Los tokens sólo se reutilizan en memoria y se renuevan antes de su expiración. Los valores de secretos siempre se vuelven a leer. Las métricas de proceso usan contadores y tiempo acumulado sin etiquetas de nombres, paths o destinos.

La fuente de ejecución soportada es **Core**. El contrato de binding transporta IDs, revisiones, operación y contexto. El protocolo de ejecución remota de agentes todavía no ofrece la autorización y los perfiles locales necesarios. Una comprobación dirigida a un agente devuelve `AgentUnavailable`.

## Administración y API

Todas las rutas de gestión utilizan el prefijo `/api/v1/settings`. Requieren identidad autenticada incluso en modo de desarrollo. La administración global sigue la restricción existente para identidades limitadas a entornos. El administrador puede delegar capacidades mediante tokens. El permiso ordinario de edición de servicios no concede acceso a referencias.

| Ruta relativa | Operación y capacidad |
| --- | --- |
| GET /secret-providers/profiles | Catálogo de despliegue de solo lectura (`profiles`), perfiles administrados utilizables (`items`), autorizaciones directas utilizables por HTTPS (`directProfiles`) y capacidades del actor, secrets.read |
| GET /secret-providers, GET /secret-references | Listados paginados de metadatos, secrets.read |
| POST /secret-providers, PUT o DELETE /secret-providers/{id} | Alta, cambio o baja con revisión, secrets.providers.manage |
| POST /secret-providers/test, POST /secret-providers/{id}/test | Login de Universal Auth o conectividad HTTPS para Token Auth, con diagnóstico por etapa, secrets.providers.manage |
| DELETE /secret-providers/{id}/credentials | Elimina credenciales de un proveedor deshabilitado con revisión y confirmación explícita por HTTPS, secrets.providers.manage |
| GET, PUT /api/v1/security/credential-management | Consulta del estado de cifrado y cambio de política de registro con revisión por HTTPS, admin |
| POST /secret-references, PUT o DELETE /secret-references/{id} | Alta, cambio o baja con revisión, secrets.references.manage |
| POST /secret-references/{id}/approve | Aprueba la revisión persistida y su destino, secrets.bindings.approve |
| POST /secret-references/{id}/test | Lectura autorizada de prueba con respuesta sanitizada, secrets.references.manage y secrets.use |
| GET /secret-providers/{id}/usages, GET /secret-references/{id}/usages | IDs de checks relacionados, secrets.read |
| POST /secret-bindings/choices | Referencias compatibles con el borrador registrado, secrets.use |
| GET /secret-bindings/{checkId} | Binding, revisiones y opciones vigentes, secrets.use |
| PUT /secret-bindings/{checkId} | Vincula revisiones aprobadas, secrets.use y secrets.execute |
| DELETE /secret-bindings/{checkId} | Desvincula con control de concurrencia, secrets.use |
| GET /api/v1/security/audit | Auditoría administrativa y de acceso, security.audit.read |

Los checks guardan `metadata.authenticationMode` con `None` implícito para los existentes o `ExternalSecretProvider`. El preview acepta una asignación opcional de IDs y revisiones. La ejecución manual autenticada exige también los permisos ordinarios del endpoint. Las listas y el evaluador de opciones devuelven exclusivamente metadatos. Los esquemas completos están en `/openapi.json`.

## Persistencia y operación

La migración aditiva `034_external_secret_providers.sql` crea `secret_providers`, `secret_references` y `health_secret_bindings`. El entorno de Infisical del proveedor se guarda como metadato opcional en el JSON existente. Las conexiones anteriores conservan el entorno autorizado de cada referencia hasta que se acote el proveedor. Las claves foráneas protegen las dependencias. Los índices cubren el proveedor, el ámbito servicio/entorno y el uso de referencias. Las definiciones, autorizaciones, revisiones, verificaciones y atribución administrativa son metadatos. Los resultados siguen la retención de Health y la evidencia de acceso sigue la auditoría protegida. La migración conserva todos los checks y sus resultados. Instalarla con cero perfiles mantiene el monitoreo credentialless.

Migration `038_provider_credential_policy.sql` adds registration policy and the automatic key marker to existing application settings. It preserves provider IDs, credential ciphertext, references, and audit history on SQLite and PostgreSQL. Application-managed responses return fixed **Configured** markers and safe timestamps and revisions. The API has no retrieval operation for provider credentials.

En caso de `SecretBindingRevisionMismatch`, actualice los detalles de proveedor y referencia, revise el destino, apruebe y guarde de nuevo. Para `AuthenticationProfileUnavailable`, compruebe que todas las réplicas carguen el mismo perfil y que el proceso reciba las credenciales externas que requiere el método o la clave de custodia en el flujo directo. En `SecretAccessDenied` revise por separado RBAC, las políticas de salida y el acceso de la Machine Identity al proyecto, entorno y carpeta. Para incidentes TLS, compruebe SAN, caducidad, SNI y CA de confianza en el ejecutor.


## Autorización de red

En **Network / Network policies**, configure una regla exacta de **Secret provider HTTPS** para el hostname, puerto, entorno y ejecutor Core. Los destinos privados requieren autorización de la dirección. Las restricciones independientes del despliegue, DNS y TLS siguen vigentes. Consulte la [migración de instalaciones anteriores](NETWORK_AUTHORIZATION.md).
## Secret resolution caching

Core keeps successfully resolved external secret values in a bounded in-memory
cache shared by scheduled checks, manual execution, incident recovery and
connection previews. Discovery clients, including the SDK and CLI, continue
to call Core and resolve endpoint metadata independently of secret providers.
Agents and the standalone executor remain credentialless. Each Core process
has its own cache. Local encrypted secrets and direct monitoring credentials
continue to open their custody envelopes for each use.

Manage the live policy in **Settings → Secrets → Secret caching** or with the
[Alauda CLI](CLI.md#secret-cache-administration). The defaults enable caching
with a 300-second TTL, a capacity of 1,000 entries per process, and one
authentication refresh. The TTL accepts 0–86,400 seconds. Capacity accepts
1–10,000 entries. A registered external secret can inherit the default, set a
custom TTL, or select **Do not cache**. Inherited TTL zero disables inherited
caching. Global disable takes precedence over every override. Group members
apply their own TTLs.

TTL begins when resolution succeeds. Cache hits leave expiry unchanged. Any
credential or lease deadline returned by an adapter caps the effective TTL.
Infisical individual reads currently return static values to this adapter.
Its machine authentication token is separate from the returned secret. Stale
reuse is unavailable because individual reads give Core no reliable upstream
revocation or lease evidence. The policy only accepts `allowExpiredSecrets`
set to `false` and `staleGraceSeconds` set to `0`.

Cache keys bind the registered definition, provider and credential revisions,
secret location, mapped environment, execution binding, group and current
authorization scope. Core checks live credentials for the caller, verifies
the exact consumer binding and applies the shared Network policy before use.
The service connection still goes through peer pinning and the configured TLS
checks. Compatible requests share one bounded provider read. Each waiter keeps
its own deadline. At capacity Core evicts the oldest insertion. Expired values
are cleared automatically, with bounded metadata available for inspection.

Policy updates and **Invalidate all cached secrets** advance a shared policy
revision. Per-secret invalidation advances that secret's cache revision without
deleting the definition or changing its binding. Secret, provider, binding and
group changes invalidate the corresponding authorizations or cache identities.
The receiving Core clears obsolete values in memory for administrative cache,
secret, provider, group and binding operations. Other replicas enforce the new
revision or grant at their next admission. Unused bytes on those replicas can
remain resident until expiry. In-flight reads recheck the current authorization
and revisions before delivery. Core clears mutable buffers where practical.
Process memory still contains live credentials and remains a security boundary.

On a recognized rejection of a cached credential, Core discards the rejected
generation and can resolve the group again for one authentication retry within
the original execution deadline. Redis retries `AUTH` before `PING`. PostgreSQL
retries session authentication before the fixed `SELECT 1`. HTTP/HTTPS retries
GET or HEAD after a 401. Permission denials, transport errors and failed result
assertions do not trigger retries. A refresh failure retains the original
authentication rejection and records the refresh outcome in stage details.

Use **Cache and test resolution** from a registered secret's actions to inspect
this Core process's metadata, invalidate its cached values, or test provider
resolution for a selected environment. **Test resolution** always checks the
provider for an external reference, returns a masked outcome and leaves the
execution cache untouched. During a provider outage, **Technical details** in
the health execution shows whether secret resolution used memory, contacted the
provider, or attempted a refresh. A timeout without a valid value leaves
authentication unexecuted and service health Unknown. Compare the resolved
environment and provider's Network policy before changing the binding.
