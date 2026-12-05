# Proveedores externos para Health Checks

Core admite tres fuentes complementarias de evidencia. Los checks existentes siguen usando su configuración credentialless. Un check de instancia con objetivo `OperationalHealth` puede utilizar referencias externas aprobadas. Los reportes de aplicaciones mantienen su identidad, caducidad y observaciones independientes.

## Configurar Infisical y Core en desarrollo

La resolución en Core requiere `server.devMode: true`, `auth.enabled: true` y `secretProviders.enableDevelopmentResolution: true`. Utilice identidades de prueba. En producción Core mantiene vacío el registro de adaptadores. El despliegue debe excluir las credenciales de arranque del proceso, sus archivos y su entorno. La ejecución de producción queda pendiente de un ejecutor aislado con identidad y política locales.

1. Cree una Machine Identity dedicada a la monitorización en Infisical, habilite Universal Auth y asígnele un rol de proyecto con lectura de los secretos concretos de monitorización. Limite el entorno y la carpeta en Infisical. Utilice una cuenta de servicio del destino con permisos mínimos.
2. Inyecte el client ID y el client secret al proceso mediante el gestor de despliegue. Los nombres de ambas variables deben comenzar por `ALAUDA_INFISICAL_`. Configure el perfil en el archivo YAML que Core carga mediante `REGISTRY_CONFIG`. Reinicie Core para aplicar cambios de perfiles en todas las réplicas. Las conexiones y aprobaciones administradas desde la interfaz se aplican en vivo.
3. Use el origen HTTPS de la región de Infisical correspondiente o el de su instalación self-hosted. Instale las CA privadas necesarias en el almacén de confianza del ejecutor. Seleccione directamente el origen final. El cliente rechaza redirecciones.
4. Autorice separadamente el tráfico al proveedor y al servicio en **Security → Network policies**. Puede usar una regla con protocolo **Secret provider HTTPS**, entorno exacto, servicio **All services**, ejecutor **Core**, hostname del proveedor y puerto 443. La autorización del servicio monitorizado debe usar su propio protocolo, puerto, servicio y entorno. Las restricciones del despliegue y las reglas Deny se siguen aplicando. Una regla Deny de HTTPS también restringe el tráfico de Infisical cuando coinciden las demás dimensiones.

```yaml
auth:
  enabled: true
secretProviders:
  authenticationProfiles:
    - id: infisical-development
      type: Infisical
      authenticationMethod: UniversalAuth
      allowedProviderUrl: https://us.infisical.com
      clientIdEnvironmentVariable: ALAUDA_INFISICAL_DEV_CLIENT_ID
      clientSecretEnvironmentVariable: ALAUDA_INFISICAL_DEV_CLIENT_SECRET
      allowedEnvironments: ["<alauda-environment-id>"]
      allowedProjects: ["<infisical-project-id>"]
      allowedProviderEnvironments: ["dev"]
      allowedSecretPaths: ["/monitoring"]
```

Sustituya los identificadores entre ángulos por identificadores reales. Las cuatro listas de alcance son opcionales. Cuando se especifican, constituyen límites locales. Cada conexión persistente selecciona exactamente un entorno Alauda, un proyecto y una carpeta raíz. Pueden registrarse varias conexiones con diferentes alcances. El valor del secreto de un servicio nunca se configura en este YAML.

El adaptador utiliza las dos operaciones HTTP documentadas por Infisical. Envía el login al origen del perfil y recupera exclusivamente un secreto compartido por nombre. Envía explícitamente `includeImports=false` y `expandSecretReferences=false`. Comprueba el proyecto, entorno, carpeta, nombre, tipo y visibilidad de la respuesta. [Universal Auth](https://infisical.com/docs/api-reference/endpoints/universal-auth/login) · [Lectura individual](https://infisical.com/docs/api-reference/endpoints/secrets/read)

## Ejemplo de Redis con TLS

1. En **Settings → Secret Providers → Providers**, registre la conexión con el perfil del despliegue. Especifique el proyecto, la carpeta y el entorno de Alauda. **Test connection** valida Universal Auth. El estado de verificación en la tabla caduca tras cinco minutos.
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
| GET /secret-providers/profiles | Metadatos públicos de los perfiles registrados y capacidades del actor, secrets.read |
| GET /secret-providers, GET /secret-references | Listados paginados de metadatos, secrets.read |
| POST /secret-providers, PUT o DELETE /secret-providers/{id} | Alta, cambio o baja con revisión, secrets.providers.manage |
| POST /secret-providers/test, POST /secret-providers/{id}/test | Verificación de perfil propuesto o guardado, secrets.providers.manage |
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

La migración aditiva `034_external_secret_providers.sql` crea `secret_providers`, `secret_references` y `health_secret_bindings`. Las claves foráneas protegen las dependencias. Los índices cubren el proveedor, el ámbito servicio/entorno y el uso de referencias. Las definiciones, autorizaciones, revisiones, verificaciones y atribución administrativa son metadatos. Los resultados siguen la retención de Health y la evidencia de acceso sigue la auditoría protegida. La migración conserva todos los checks y sus resultados. Instalarla con cero perfiles mantiene el monitoreo credentialless.

En caso de `SecretBindingRevisionMismatch`, actualice los detalles de proveedor y referencia, revise el destino, apruebe y guarde de nuevo. Para `AuthenticationProfileUnavailable`, compruebe que todas las réplicas carguen el mismo perfil y que el proceso reciba las dos variables externas. En `SecretAccessDenied` revise por separado RBAC, las políticas de salida y el acceso de la Machine Identity al proyecto, entorno y carpeta. Para incidentes TLS, compruebe SAN, caducidad, SNI y CA de confianza en el ejecutor.
