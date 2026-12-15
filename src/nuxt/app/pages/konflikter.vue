<script setup lang="ts">
// Konfliktkön visas nu under dagsvyn på /bookings - den här adressen
// skickar bara vidare dit, och landar vid konfliktsektionen.
await navigateTo('/bookings#konflikter', { replace: true })
</script>

<template>
  <div />
</template>
