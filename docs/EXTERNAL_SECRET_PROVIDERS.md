# Proveedores externos para Health Checks

Core admite tres fuentes complementarias de evidencia. Los checks existentes siguen usando su configuración credentialless. Un check de instancia con objetivo `OperationalHealth` puede utilizar referencias externas aprobadas. Los reportes de aplicaciones mantienen su identidad, caducidad y observaciones independientes.

## Optional Infisical integration

Alauda inicia con SQLite o PostgreSQL sin configurar Infisical. Abra **Settings → Secret providers**. El formulario muestra las credenciales compatibles del despliegue y explica los perfiles deshabilitados, inválidos o sin credenciales. **Secret references** es un destino separado dentro de Settings. Core carga perfiles y límites al iniciar.

### 1. Requisitos de seguridad

La resolución requiere un Core aislado para pruebas con `server.devMode: true`, `auth.enabled: true` y `secretProviders.enableDevelopmentResolution: true`. Es el mismo requisito para un contenedor y para cualquier otro despliegue. Core en producción no registra adaptadores y tampoco deben suministrársele credenciales de Infisical.

- Cree una Machine Identity dedicada a la monitorización. **Universal Auth** usa el Client ID y el Client Secret. **Token Auth** usa un access token emitido para esa identidad. Conceda lectura de los secretos concretos en el proyecto, entorno y rutas necesarios. [Universal Auth de Infisical](https://infisical.com/docs/documentation/platform/identities/universal-auth) · [Token Auth de Infisical](https://infisical.com/docs/documentation/platform/identities/token-auth)
- Configure el origen HTTPS exacto de Infisical Cloud o de su instalación self-hosted, con el puerto si corresponde. Use un origen sin credenciales, ruta, query ni barra final. Core valida la identidad y la cadena del certificado y rechaza redirecciones. Para una CA privada, incorpórela al almacén de confianza de Core o indique su archivo PEM con `health.tlsRootCAFile`.
- Mantenga el proveedor dentro de los límites de red y puerto del despliegue. En **Security → Network policies**, autorice **Secret provider HTTPS** para el hostname, puerto, entorno Alauda y ejecutor **Core**, con **All services**. Autorice por separado el servicio monitorizado con su protocolo y destino. Los bloqueos del despliegue y las reglas Deny siguen vigentes.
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

Para autorizar la entrada directa desde Alauda, declare un perfil con `direct: true` y las cuatro listas de alcance. En este flujo el YAML no contiene referencias a las variables del Client ID, Client Secret ni access token. Indique el certificado y la clave privada mediante rutas accesibles para Core. El ejemplo usa Token Auth. Para Universal Auth, cree un perfil propio con `authenticationMethod: UniversalAuth`.

```yaml
server:
  devMode: true
  tlsCert: "<core-certificate-path>"
  tlsKey: "<core-private-key-path>"
auth:
  enabled: true
secretProviders:
  enableDevelopmentResolution: true
  authenticationProfiles:
    - id: infisical-direct-token
      direct: true
      type: Infisical
      authenticationMethod: TokenAuth
      allowedProviderUrl: https://app.infisical.com
      allowedEnvironments: ["<alauda-environment-id>"]
      allowedProjects: ["<infisical-project-id>"]
      allowedProviderEnvironments: ["<infisical-environment-slug>"]
      allowedSecretPaths: ["/monitoring"]
```

### 3. Variables de entorno

Suministre los valores al proceso Core mediante el mecanismo protegido de su despliegue. Los nombres de las tres variables de credenciales administradas son ejemplos configurables. Core lee sus valores del entorno. Un archivo montado puede entregar el YAML con las referencias a estas variables.

| Variable | Formato y propósito | Sensibilidad | Requisito |
| --- | --- | --- | --- |
| `REGISTRY_CONFIG` | Ruta al archivo YAML desde Core. En un contenedor, use la ruta dentro del contenedor. | Configuración sin valores secretos | Opcional si `--config` ya selecciona el archivo o se utiliza el `config.yaml` predeterminado. |
| `ALAUDA_INFISICAL_DEV_CLIENT_ID` | Client ID emitido por Universal Auth, como valor individual. | Tratar como credencial | Obligatoria para el ejemplo de Universal Auth administrado. |
| `ALAUDA_INFISICAL_DEV_CLIENT_SECRET` | Client Secret emitido por Universal Auth. | Secreto | Obligatoria para el ejemplo de Universal Auth administrado. |
| `ALAUDA_INFISICAL_DEV_ACCESS_TOKEN` | Token de la Machine Identity emitido por Infisical, sin espacios ni saltos de línea. | Secreto | Obligatoria para el ejemplo de Token Auth administrado. |
| `ALAUDA_INFISICAL_CUSTODY_KEY` | Clave aleatoria de 32 bytes, codificada en Base64 estándar. | Clave de cifrado | Obligatoria para **Configure credentials**. Un valor ausente o inválido inhabilita este flujo. |

Proteja los valores de las credenciales y la clave de custodia. Manténgalos fuera del YAML, repositorio, historial de comandos, logs y backups de la base de datos. En Docker, restrinja el acceso al daemon y a los metadatos del contenedor. La clave de custodia protege las credenciales de la Machine Identity con AES-256-GCM. Conserve una copia protegida de la clave por separado. La restauración requiere la clave original y la autorización de despliegue compatible. Core puede descifrar las credenciales si tiene acceso a la clave. Los valores recuperados de los secretos monitorizados no se guardan en la base.

### 4. Aplicar la configuración

Core carga los perfiles, los límites, TLS y la clave de custodia al iniciar. Aplique los cambios a todas las instancias Core antes de usar los perfiles actualizados.

#### Docker standalone

1. Actualice el YAML de Alauda en el montaje existente. Si incorpora un montaje, apunte `REGISTRY_CONFIG` a la ruta interna y use acceso de solo lectura para el YAML y los archivos TLS.
2. Si solo cambió el contenido del YAML montado, reinicie el contenedor existente. Si cambian las variables, los montajes u otras opciones del contenedor, recréelo con la misma imagen publicada y la configuración existente. Un reinicio reutiliza las variables con las que se creó el contenedor. [Docker container restart](https://docs.docker.com/reference/cli/docker/container/restart/) · [Docker container run](https://docs.docker.com/reference/cli/docker/container/run/)
3. Antes de recrear, haga un respaldo y preserve cualquier dato que resida solo en la capa escribible del contenedor. Vuelva a conectar el mismo volumen o bind mount de datos, o la misma base externa, y conserve redes, puertos, política de reinicio y demás opciones. La imagen oficial usa `/data` para SQLite por defecto.
4. Si habilita TLS nativo en Core, actualice clientes, proxy y comprobaciones de salud para utilizar el HTTPS de confianza. El health check predeterminado de la imagen consulta `/healthz` por HTTP y requiere un ajuste en ese caso.

#### Docker Compose

Actualice el YAML montado y las variables protegidas del servicio Core en su configuración Compose existente. Reinicie el servicio si solo cambió el contenido del YAML. Si cambian variables o propiedades del contenedor, ejecute `docker compose up -d --no-deps --no-build <servicio-core>` desde su proyecto habitual y sustituya `<servicio-core>` por el nombre del servicio. Conserve la imagen publicada, los volúmenes, las redes y los puertos del despliegue. [Docker Compose up](https://docs.docker.com/reference/cli/docker/compose/up/)

#### Otros despliegues

Actualice el YAML y el entorno con su gestor actual y reinicie el proceso Core para aplicar ambos. Preserve el mismo almacenamiento y las opciones existentes. Los scripts del repositorio son utilidades de desarrollo local. [Desarrollo local](DEVELOPMENT.md#local-infisical-development)

### 5. Registrar y verificar el proveedor

1. Abra **Settings → Secret providers → Add provider**. Para **Use deployment credentials**, seleccione el perfil cargado. Para **Configure credentials**, elija el método autorizado e ingrese el Client ID y Client Secret o el access token en el formulario HTTPS. Seleccione el proyecto, entorno y ruta aprobados.
2. Ejecute **Test connection** y guarde el proveedor. Universal Auth verifica el login sin leer secretos. Token Auth verifica HTTPS con `GET /api/status` sin enviar el token. La autenticación y el acceso de ese token se comprueban con una referencia individual aprobada.
3. En **Secret references**, guarde la referencia al secreto individual, haga aprobar el binding del destino y ejecute **Test access**. Solo después asigne las referencias al check. El adaptador lee por nombre y deshabilita imports y expansión de referencias. [Login de Universal Auth](https://infisical.com/docs/api-reference/endpoints/universal-auth/login) · [Lectura individual](https://infisical.com/docs/api-reference/endpoints/secrets/read)

Registrar el proveedor, reemplazar credenciales directas, aprobar bindings y cambiar referencias son operaciones en caliente. Un cambio de método, origen o alcance exige credenciales nuevas. Una edición sin reemplazo conserva el cifrado existente. Cambiar la revisión del proveedor requiere volver a aprobar los bindings afectados. Reemplace manualmente los tokens vencidos o revocados. Cambiar la clave de custodia no vuelve a cifrar registros existentes. Si pierde la clave original, suministre una nueva y reemplace las credenciales desde Alauda.

## Ejemplo de Redis con TLS

1. En **Settings → Secret Providers → Providers**, registre la conexión con el perfil del despliegue. Especifique el proyecto, el entorno de Infisical, la carpeta y el entorno de Alauda. La URL se hereda del perfil. **Test connection** valida Universal Auth y registra las etapas verificadas. El alcance de lectura queda sin verificar hasta una prueba explícita de una referencia aprobada. El estado de verificación en la tabla caduca tras cinco minutos.
2. En **Secret references**, cree una referencia de tipo **credential** al password del usuario de monitorización. Seleccione el mismo proyecto, el entorno de Infisical, por ejemplo `dev`, la carpeta `/monitoring/redis` y el nombre `REDIS_MONITOR_PASSWORD`.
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

En caso de `SecretBindingRevisionMismatch`, actualice los detalles de proveedor y referencia, revise el destino, apruebe y guarde de nuevo. Para `AuthenticationProfileUnavailable`, compruebe que todas las réplicas carguen el mismo perfil y que el proceso reciba las credenciales externas que requiere el método o la clave de custodia en el flujo directo. En `SecretAccessDenied` revise por separado RBAC, las políticas de salida y el acceso de la Machine Identity al proyecto, entorno y carpeta. Para incidentes TLS, compruebe SAN, caducidad, SNI y CA de confianza en el ejecutor.
